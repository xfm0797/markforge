// Package build 实现站点构建管线：
//
//	读配置 → 载入主题 → 解析内容 → 渲染 Markdown（并行）→ 运行插件
//	→ 组装站点数据 → 渲染模板 → 写盘 → 运行 afterBuild 插件
//
// 增量策略：
//   - 内容层：以源文件 SHA-256 为键复用 Markdown 渲染结果；
//   - 页面层：给每个输出页算"渲染输入指纹"，命中则跳过模板执行与写盘
//     （见 render_cache.go：这是依赖图的一种实现形式，把该页实际读到的
//     数据全部哈希进指纹，而不是维护一张容易算漏的依赖边表）；
//   - 写盘层：目标文件内容一致时跳过写入，避免开发服务器反复触发变更。
//   - 清理层：页面集合只增不减且输出目录无外来文件时跳过全目录遍历。
//
// 1 万篇文章的实测（见 scale_test.go）：
//
//	全量 3.6 s → 无改动 0.39 s → 改一篇标题 0.57 s（渲染 9 页）。
package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/markdown"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/site"
	"github.com/markforge/markforge/internal/theme"
	"github.com/markforge/markforge/internal/tpl"
)

// Progress 描述构建进度（通过 SSE/WebSocket 推送给前端）。
type Progress struct {
	Phase   string `json:"phase"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Message string `json:"message"`
}

// Result 是一次构建的结果摘要。
type Result struct {
	Posts      int           `json:"posts"`
	Pages      int           `json:"pages"`
	Files      int           `json:"files"`
	Rendered   int           `json:"rendered"` // 本次实际执行模板的页面数
	Skipped    int           `json:"skipped"`  // 页面级缓存命中、直接复用的页面数
	Duration   time.Duration `json:"duration"`
	CacheHits  int           `json:"cacheHits"`
	Warnings   []string      `json:"warnings"`
	OutputDir  string        `json:"outputDir"`
	ThemeName  string        `json:"themeName"`
	FinishedAt time.Time     `json:"finishedAt"`
	// Phases 记录各阶段耗时（毫秒），用于回答"构建时间花在哪"。
	Phases map[string]int64 `json:"phasesMs,omitempty"`
}

// Builder 是可复用的构建器（持有缓存与主题指纹，适合开发服务器反复调用）。
type Builder struct {
	Root string
	Cfg  *config.Config
	Reg  *plugin.Registry
	Load *theme.Loader

	log      func(level, msg string)
	progress func(Progress)

	cache       *Cache
	renderCache *renderCache
	written     map[string]bool
	inAfter     bool // 正在执行 afterBuild 钩子：此刻写入的产物记为 extras
	extras      []string
	mu          sync.Mutex
	warns       []string
}

// New 构造构建器。
func New(root string, cfg *config.Config, reg *plugin.Registry, loader *theme.Loader) *Builder {
	b := &Builder{
		Root: root,
		Cfg:  cfg,
		Reg:  reg,
		Load: loader,
		log:  func(level, msg string) {},
	}
	b.cache = loadCache(filepath.Join(root, ".markforge", "cache.json"))
	b.renderCache = loadRenderCache(filepath.Join(root, ".markforge", "render-cache.json"))
	return b
}

// WithLogger 设置日志回调。
func (b *Builder) WithLogger(fn func(level, msg string)) *Builder {
	if fn != nil {
		b.log = fn
	}
	return b
}

// WithProgress 设置进度回调。
func (b *Builder) WithProgress(fn func(Progress)) *Builder {
	if fn != nil {
		b.progress = fn
	}
	return b
}

func (b *Builder) emit(p Progress) {
	if b.progress != nil {
		b.progress(p)
	}
}

func (b *Builder) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	b.mu.Lock()
	b.warns = append(b.warns, msg)
	b.mu.Unlock()
	b.log("warn", msg)
}

// Build 执行一次完整构建。
func (b *Builder) Build(ctx context.Context) (*Result, error) {
	start := time.Now()
	b.warns = nil
	b.written = map[string]bool{}
	b.extras = nil
	b.inAfter = false

	outDir := b.Cfg.Abs(b.Root, b.Cfg.Build.OutputDir)
	res := &Result{OutputDir: outDir, Phases: map[string]int64{}}
	// 阶段打点：每次 emit 前记录上一阶段耗时。
	lastMark := start
	mark := func(name string) {
		now := time.Now()
		res.Phases[name] = now.Sub(lastMark).Milliseconds()
		lastMark = now
	}

	// ---- 1. 主题 ----
	mark("load")
	b.emit(Progress{Phase: "theme", Message: "载入主题"})
	th, err := b.Load.Load(b.Cfg.Theme.Name)
	if err != nil {
		return nil, fmt.Errorf("载入主题失败: %w", err)
	}
	res.ThemeName = th.Name
	// 主题是用户可改的目录，问题往往表现为"构建成功但页面不对"，
	// 因此把可判定的缺陷转成警告暴露出来，而不是静默渲染。
	for _, w := range th.Validate() {
		b.warn("主题 %s: %s", th.Name, w)
	}

	mdRenderer := markdown.New(markdown.Options{
		Highlight:      b.Cfg.Build.Highlight,
		HighlightStyle: b.Cfg.Build.HighlightStyle,
		Unsafe:         true,
		Math:           true,
	})
	eng, err := tpl.New(th, b.Cfg, func(s string) (template.HTML, error) {
		out, err := mdRenderer.RenderString(s, b.Reg)
		if err != nil {
			return "", err
		}
		return template.HTML(out), nil
	})
	if err != nil {
		return nil, fmt.Errorf("初始化模板失败: %w", err)
	}

	// ---- 2. 内容 ----
	mark("theme")
	b.emit(Progress{Phase: "content", Message: "扫描内容目录"})
	all, err := content.LoadDir(b.Root, b.Cfg.Build.ContentDir)
	if err != nil {
		return nil, fmt.Errorf("读取内容失败: %w", err)
	}
	posts, pages := b.selectContent(all)
	for _, p := range posts {
		p.URL = content.Permalink(p, b.Cfg.Build.Permalink)
	}
	for _, p := range pages {
		p.URL = pageURL(p)
	}
	for _, p := range append(append([]*content.Post{}, posts...), pages...) {
		p.OutputPath = outputPathFor(p.URL)
	}

	// ---- 3. 渲染 Markdown（并行 + 增量） ----
	mdKey := markdownKey(b.Cfg)
	pluginKey := pluginKey(b.Reg, b.Cfg)
	cacheValid := b.cache != nil && b.cache.MarkdownKey == mdKey && b.cache.PluginKey == pluginKey
	if !cacheValid {
		b.cache = newCache(mdKey, pluginKey)
	}

	total := len(posts) + len(pages)
	mark("content")
	b.emit(Progress{Phase: "markdown", Total: total, Message: "渲染 Markdown"})
	hits, err := b.renderAll(ctx, append(append([]*content.Post{}, posts...), pages...), mdRenderer, cacheValid)
	if err != nil {
		return nil, err
	}
	res.CacheHits = hits

	// ---- 4. 插件：渲染后变换 ----
	for _, p := range append(append([]*content.Post{}, posts...), pages...) {
		pc := &plugin.PageContext{Config: b.Cfg, Post: p, HTML: string(p.Content)}
		if err := b.Reg.TransformHTML(pc); err != nil {
			return nil, err
		}
		p.Content = template.HTML(pc.HTML)
	}

	// ---- 5. 组装站点数据 ----
	content.SortPosts(posts)
	pagesSorted := make([]*content.Post, len(pages))
	copy(pagesSorted, pages)
	sort.SliceStable(pagesSorted, func(i, j int) bool {
		if pagesSorted[i].Weight != pagesSorted[j].Weight {
			return pagesSorted[i].Weight < pagesSorted[j].Weight
		}
		return pagesSorted[i].Title < pagesSorted[j].Title
	})
	st := site.New(b.Cfg, posts, pagesSorted, eng.ThemeParams())
	st.DraftMode = b.Cfg.Server.DraftMode && b.Cfg.Build.Drafts
	st.Stats.BuildMS = 0

	bc := &plugin.BuildContext{
		Config:    b.Cfg,
		Site:      st,
		Posts:     posts,
		Pages:     pagesSorted,
		OutputDir: outDir,
		Log:       b.log,
	}
	bc.WriteFile = func(rel string, data []byte) error {
		return b.write(outDir, rel, data)
	}

	mark("markdown")
	b.emit(Progress{Phase: "hooks", Message: "执行插件钩子"})
	if err := b.Reg.BeforeBuild(bc); err != nil {
		return nil, err
	}

	// ---- 6. 准备输出目录 ----
	// 注意：这里不再"先清空再全量写"。清空会让每次热重载都重写所有文件，
	// 增量完全失效；改为构建成功后再删除本次未产出的历史文件（见 prune）。
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}

	// ---- 7. 静态资源 ----
	mark("hooks")
	b.emit(Progress{Phase: "assets", Message: "复制静态资源"})
	if err := b.copyThemeAssets(th, outDir); err != nil {
		return nil, err
	}
	if err := b.copyStatic(outDir); err != nil {
		return nil, err
	}
	if err := b.copyContentAssets(outDir); err != nil {
		return nil, err
	}

	// ---- 8. 渲染页面 ----
	mark("assets")
	b.emit(Progress{Phase: "template", Total: total + 5, Message: "渲染页面"})
	sk := siteKey(b.Cfg, th, eng.ThemeParams(), pluginKey, st.DraftMode)
	var prevPages map[string]string
	var prevExtras []string
	prevRender := b.renderCache
	if b.Cfg.Build.Incremental && b.renderCache != nil {
		prevPages = b.renderCache.Pages
		prevExtras = b.renderCache.Extras
	}
	files, rendered, skipped, nextPages, err := b.renderSite(eng, st, posts, pagesSorted, outDir, sk, prevPages)
	if err != nil {
		return nil, err
	}
	res.Files = files
	res.Rendered = rendered
	res.Skipped = skipped
	var nextRender *renderCache
	if b.Cfg.Build.Incremental {
		nextRender = &renderCache{Version: renderCacheVersion, SiteKey: sk, Pages: nextPages}
	}

	mark("template")
	// ---- 9. 清理陈旧产物 ----
	// 放在 afterBuild 之前：插件（尤其是进程外插件）可能直接往输出目录写文件，
	// 这些文件不受 b.written 记录，若在其后清理会被误删。
	if b.Cfg.Build.CleanOutput {
		// 页面集合相比上次"只增不减"时不可能有需要删除的产物，
		// 省掉一次 1.1 万文件的目录遍历（实测 ~145 ms）。
		if needPrune(prevPages, nextPages) || b.distDrift(outDir, nextPages, prevExtras) {
			if err := b.prune(outDir, prevExtras); err != nil {
				b.warn("清理陈旧产物失败: %v", err)
			}
		}
	}

	mark("prune")
	// ---- 10. afterBuild 插件（sitemap/rss 等） ----
	b.mu.Lock()
	b.inAfter = true
	b.mu.Unlock()
	err = b.Reg.AfterBuild(bc)
	b.mu.Lock()
	b.inAfter = false
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}

	mark("afterBuild")
	currentExtras := b.extrasSet()
	// 上一轮 extras 一直保留到钩子成功，避免失败构建把最后一份可用产物删掉。
	// 若同一路径已被本轮普通页面或静态资源接管，则不能按旧 extras 删除。
	if b.Cfg.Build.CleanOutput {
		if err := b.pruneStaleExtras(outDir, prevExtras, currentExtras); err != nil {
			b.warn("清理陈旧插件产物失败: %v", err)
		}
	}
	if nextRender != nil {
		nextRender.Extras = currentExtras
		b.renderCache = nextRender
	}
	// ---- 11. 缓存落盘 ----
	// 全部命中说明缓存与磁盘一致，不必重写：万篇站点的缓存 JSON 约 30 MB，
	// 每次序列化 + 落盘要 80 ms 左右，而热重载时它几乎从不变化。
	if !(cacheValid && hits == total && total > 0) {
		if err := saveCache(filepath.Join(b.Root, ".markforge", "cache.json"), b.cache); err != nil {
			b.warn("写入构建缓存失败: %v", err)
		}
	}
	if b.Cfg.Build.Incremental {
		// 页面集合与指纹都没变时不必重写（热重载最常见的情况）。
		changed := b.renderCache == nil || prevRender == nil ||
			b.renderCache.SiteKey != prevRender.SiteKey || !samePages(prevRender.Pages, b.renderCache.Pages) ||
			!slices.Equal(prevRender.Extras, b.renderCache.Extras)
		if changed {
			if err := saveRenderCache(filepath.Join(b.Root, ".markforge", "render-cache.json"), b.renderCache); err != nil {
				b.warn("写入页面缓存失败: %v", err)
			}
		}
	}

	mark("cache")
	res.Posts = len(posts)
	res.Pages = len(pagesSorted)
	res.Files = len(b.written)
	res.Duration = time.Since(start)
	res.Warnings = append([]string(nil), b.warns...)
	res.FinishedAt = time.Now()
	b.emit(Progress{Phase: "done", Done: res.Files, Total: res.Files, Message: "构建完成"})
	return res, nil
}

// selectContent 按类型拆分文章/页面，并过滤草稿与未来文章。
func (b *Builder) selectContent(all []*content.Post) (posts, pages []*content.Post) {
	now := time.Now()
	for _, p := range all {
		if p.Draft && !b.Cfg.Build.Drafts {
			continue
		}
		// 未来文章按"晚于当前时刻"判定：之前用 now+24h 会把明天的文章
		// 也当成已发布，导致首页提前出现未到期的内容。
		if !b.Cfg.Build.Future && p.DateParsed.After(now) {
			continue
		}
		if p.Kind == content.KindPage {
			pages = append(pages, p)
			continue
		}
		posts = append(posts, p)
	}
	return
}

// renderAll 并行渲染 Markdown，命中缓存时直接复用结果。
type renderOutcome struct {
	index int
	entry *CacheEntry
	hit   bool
	err   error
}

func (b *Builder) renderAll(ctx context.Context, list []*content.Post, r *markdown.Renderer, cacheValid bool) (int, error) {
	if len(list) == 0 {
		return 0, nil
	}
	workers := b.Cfg.Build.Parallel
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > len(list) {
		workers = len(list)
	}
	// 快照缓存：worker 只读快照，避免与主循环写缓存并发冲突
	snapshot := make(map[string]*CacheEntry, len(b.cache.Entries))
	for k, v := range b.cache.Entries {
		snapshot[k] = v
	}
	jobs := make(chan int)
	results := make(chan renderOutcome, len(list))
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				p := list[idx]
				if cacheValid {
					if e, ok := snapshot[p.SourcePath]; ok && e.Hash == p.Hash {
						results <- renderOutcome{index: idx, entry: e, hit: true}
						continue
					}
				}
				out, err := r.Render(p.Body, b.Reg)
				if err != nil {
					results <- renderOutcome{index: idx, err: fmt.Errorf("%s: %w", p.SourcePath, err)}
					continue
				}
				e := &CacheEntry{
					Hash:     p.Hash,
					HTML:     string(out.HTML),
					Summary:  string(out.Summary),
					Headings: out.Headings,
				}
				results <- renderOutcome{index: idx, entry: e}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range list {
			select {
			case <-ctx.Done():
				return
			case jobs <- i:
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	hits := 0
	done := 0
	for res := range results {
		if res.err != nil {
			return 0, res.err
		}
		p := list[res.index]
		p.Content = template.HTML(res.entry.HTML)
		p.SummaryHTML = template.HTML(res.entry.Summary)
		p.Headings = res.entry.Headings
		if res.hit {
			hits++
		}
		b.cache.Entries[p.SourcePath] = res.entry
		done++
		if done%20 == 0 || done == len(list) {
			b.emit(Progress{Phase: "markdown", Done: done, Total: len(list), Message: "渲染 Markdown"})
		}
	}
	return hits, ctx.Err()
}

// pageJob 是一个待渲染的输出页面。
type pageJob struct {
	url    string
	layout string
	view   *site.View
	// key 是该页的渲染输入指纹；与上次构建一致且产物仍在时可跳过渲染。
	// 为空表示不可缓存（例如含生成时间戳的元数据文件）。
	key string
	// raw 非空时直接写盘（例如别名重定向页），不走模板。
	raw []byte
}

// statsExposure 判断"哪些布局会渲染站点聚合值 .Site.Stats"。
//
// 这是页面级缓存的一个真实坑：paper 与 minimal 都把总字数印在首页/归档，
// 只要它出现在某类页面里，改任何一篇文章都会让这类页面的输出变化，
// 聚合指纹就必须进那类页面的指纹——否则会出现"字数还是旧的"。
//
// 但也不能一刀切地塞给所有页面：分类页、文章页通常不印聚合值，
// 若一并失效，万篇站点"改一篇"会从 20 个页面变成 1000+ 个页面重渲染。
// 所以这里按布局逐个判定，并区分"公共外壳"（base 与 partials）——
// 外壳命中意味着每一页都要带上聚合指纹，那是主题的代价，不是缓存的错。
type statsExposure struct {
	shell   bool            // base/partials 引用了聚合值 → 全站页面都要带
	layouts map[string]bool // 布局名 → 是否引用聚合值
}

func newStatsExposure(th *theme.Theme) *statsExposure {
	e := &statsExposure{layouts: make(map[string]bool, len(th.Layouts))}
	for name, src := range th.Layouts {
		has := strings.Contains(src, "Stats")
		e.layouts[name] = has
		if has && (strings.Contains(name, "partial") || strings.HasPrefix(name, "base")) {
			e.shell = true
		}
	}
	return e
}

// key 返回该布局应携带的聚合指纹：不渲染聚合值时为固定空串，
// 这样指纹结构稳定，也不会误判失效。
func (e *statsExposure) key(layout, stKey string) string {
	if e.shell || e.layouts[layout] {
		return stKey
	}
	return ""
}

// renderSite 渲染首页（含分页）、文章、页面、归档、分类、404。
//
// 各页面之间没有数据依赖，因此先收集任务再并行执行：500 篇文章的模板渲染
// 从串行的 ~200ms 降到单核的 1/N。模板执行本身是并发安全的
// （html/template 只读，每个任务各用自己的 Buffer）。
//
// sk 是站点级指纹，prev 是上一次构建的「输出路径 → 页面指纹」表。
// 指纹相同且产物文件仍存在时跳过模板执行与写盘比较——这是万篇站点
// 热重载从 2s 降到毫秒级的关键。
func (b *Builder) renderSite(eng *tpl.Engine, st *site.Site, posts, pages []*content.Post, outDir, sk string, prev map[string]string) (files, rendered, skipped int, next map[string]string, err error) {
	jobs := make([]pageJob, 0, len(posts)+len(pages)+8)
	next = make(map[string]string, len(jobs))
	// 每篇文章的指纹只算一次：它会出现在文章页、首页、归档、标签页
	// 以及相邻文章的上下篇里，重复计算是纯浪费。
	fps := make(map[*content.Post]string, len(posts)+len(pages))
	for _, p := range posts {
		fps[p] = postFingerprint(p)
	}
	for _, p := range pages {
		fps[p] = postFingerprint(p)
	}
	// 站点聚合值（篇数/字数）与"每页都渲染的模板"（base/partials）的关系：
	// 聚合值变化时必须让引用它的页面失效，否则会留下"总字数还是旧的"。
	// 首页/归档/分类是天然的聚合页，一律进指纹；文章页只有主题在公共外壳里
	// 引用了 Stats 时才进——否则会退化成"改一个字全站重渲染"。
	stKey := statsFingerprint(st.Stats)
	statsExp := newStatsExposure(eng.Theme())

	add := func(url, layout string, v *site.View, key string) {
		if !eng.HasLayout(layout) {
			b.warn("布局 %s 不存在，已跳过 %s", layout, url)
			return
		}
		jobs = append(jobs, pageJob{url: url, layout: layout, view: v, key: key})
	}

	// 缺布局时直接失败：少一个 post.html 会让整站文章消失，
	// 而"跳过并继续"只会留下一个看似成功的空站点。
	th := eng.Theme()
	if err := th.RequireLayouts("home"); err != nil {
		return 0, 0, 0, nil, err
	}
	if len(posts) > 0 {
		if err := th.RequireLayouts("post"); err != nil {
			return 0, 0, 0, nil, fmt.Errorf("%w（%d 篇文章需要渲染）", err, len(posts))
		}
	}
	if len(pages) > 0 {
		if err := th.RequireLayouts("page"); err != nil {
			return 0, 0, 0, nil, fmt.Errorf("%w（%d 个独立页面需要渲染）", err, len(pages))
		}
	}

	// 首页分页
	perPage := b.Cfg.Build.Paginate
	if perPage <= 0 { // 防御：config.yaml 被手工改坏时避免除零 panic
		perPage = 10
	}
	totalPages := (len(posts) + perPage - 1) / perPage
	if totalPages == 0 {
		totalPages = 1
	}
	for page := 1; page <= totalPages; page++ {
		startIdx := (page - 1) * perPage
		endIdx := startIdx + perPage
		if endIdx > len(posts) {
			endIdx = len(posts)
		}
		url := "/"
		if page > 1 {
			url = fmt.Sprintf("/page/%d/", page)
		}
		layout := eng.Theme().ResolveLayout("home", "")
		add(url, layout, &site.View{
			Site:        st,
			Title:       st.Title,
			Kind:        "home",
			Permalink:   url,
			Posts:       posts[startIdx:endIdx],
			Paginator:   site.Paginate(posts, page, perPage, "/"),
			Description: st.Description,
		}, pageFingerprint("home", layout, sk, statsExp.key(layout, stKey),
			postsFingerprint(fps, posts[startIdx:endIdx]),
			strconv.Itoa(page), strconv.Itoa(totalPages), strconv.Itoa(len(posts))))
	}

	// 文章页 + 别名重定向
	for i, p := range posts {
		data := map[string]any{}
		var prevKey, nextKey string
		if i > 0 {
			data["Prev"] = posts[i-1]
			prevKey = fps[posts[i-1]]
		}
		if i+1 < len(posts) {
			data["Next"] = posts[i+1]
			nextKey = fps[posts[i+1]]
		}
		layout := eng.Theme().ResolveLayout("post", p.Layout)
		desc := firstNonEmpty(p.Description, excerpt(p))
		add(p.URL, layout, &site.View{
			Site:        st,
			Title:       p.Title,
			Description: desc,
			Content:     p.Content,
			Post:        p,
			Kind:        "post",
			Permalink:   p.URL,
			OGImage:     p.Cover,
			Data:        data,
		}, pageFingerprint("post", layout, sk, statsExp.key(layout, stKey), fps[p], prevKey, nextKey, desc))
		for _, alias := range p.Aliases {
			u := "/" + strings.Trim(alias, "/") + "/"
			target := p.URL
			jobs = append(jobs, pageJob{
				url: u,
				raw: []byte(redirectHTML(target)),
				key: pageFingerprint("alias-v1", u, target),
			})
		}
	}

	// 独立页面
	for _, p := range pages {
		layout := eng.Theme().ResolveLayout("page", p.Layout)
		add(p.URL, layout, &site.View{
			Site:        st,
			Title:       p.Title,
			Description: p.Description,
			Content:     p.Content,
			Post:        p,
			Kind:        "page",
			Permalink:   p.URL,
		}, pageFingerprint("page", layout, sk, statsExp.key(layout, stKey), fps[p]))
	}

	// 归档页（主题可以选择不提供 archive 布局，则整站不出归档）
	if archiveLayout := eng.Theme().ResolveLayout("archive", ""); archiveLayout != "" {
		add("/archives/", archiveLayout, &site.View{
			Site:      st,
			Title:     "归档",
			Kind:      "archive",
			Permalink: "/archives/",
			Posts:     posts,
			Data:      map[string]any{"Years": groupByYear(posts)},
		}, pageFingerprint("archive", archiveLayout, sk, statsExp.key(archiveLayout, stKey), postsFingerprint(fps, posts)))
	} else {
		b.warn("主题 %s 缺少 archive 布局，已跳过归档页", eng.Theme().Name)
	}

	// 标签 / 分类
	if taxLayout := eng.Theme().ResolveLayout("taxonomy", ""); taxLayout != "" {
		for _, t := range st.Tags {
			add(t.URL, taxLayout, &site.View{
				Site: st, Title: "#" + t.Name, Kind: "taxonomy", Permalink: t.URL,
				Posts: t.Posts, Taxonomy: t,
				Data: map[string]any{"Type": "tag"},
			}, pageFingerprint("taxonomy", taxLayout, sk, statsExp.key(taxLayout, stKey), "tag", t.Name, t.Slug, postsFingerprint(fps, t.Posts)))
		}
		for _, t := range st.Categories {
			add(t.URL, taxLayout, &site.View{
				Site: st, Title: t.Name, Kind: "taxonomy", Permalink: t.URL,
				Posts: t.Posts, Taxonomy: t,
				Data: map[string]any{"Type": "category"},
			}, pageFingerprint("taxonomy", taxLayout, sk, statsExp.key(taxLayout, stKey), "category", t.Name, t.Slug, postsFingerprint(fps, t.Posts)))
		}
	} else if len(st.Tags) > 0 || len(st.Categories) > 0 {
		b.warn("主题 %s 缺少 taxonomy 布局，已跳过标签/分类页", eng.Theme().Name)
	}

	// 404
	if eng.HasLayout("404") {
		jobs = append(jobs, pageJob{
			url:    "404.html",
			layout: "404",
			view:   &site.View{Site: st, Title: "页面不存在", Kind: "404", Permalink: "/404.html"},
			key:    pageFingerprint("404", "404", sk, statsExp.key("404", stKey)),
		})
	}

	// 构建元数据（供调试与前端展示）
	meta := map[string]any{
		"generatedAt": st.BuildTime.Format(time.RFC3339),
		"posts":       len(posts),
		"pages":       len(pages),
		"theme":       st.ThemeName,
		"version":     Version,
	}
	mb, _ := json.MarshalIndent(meta, "", "  ")
	jobs = append(jobs, pageJob{url: ".markforge-build.json", raw: mb})

	// ---- 并行执行 ----
	workers := b.Cfg.Build.Parallel
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > len(jobs) {
		workers = len(jobs)
	}
	if workers < 1 {
		workers = 1
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	idx := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				j := jobs[i]
				rel := outputPathFor(j.url)
				full, rel, pathErr := resolveOutputPath(outDir, rel)
				if pathErr != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("%s: %w", j.url, pathErr)
					}
					mu.Unlock()
					continue
				}

				// 指纹命中：模板输入没变，产物必然相同。
				// 仍确认文件存在（用户可能手动删过 dist），存在才跳过。
				if j.key != "" && prev[rel] == j.key {
					if _, statErr := os.Stat(full); statErr == nil {
						b.markWritten(rel)
						mu.Lock()
						next[rel] = j.key
						files++
						skipped++
						mu.Unlock()
						continue
					}
				}

				var data []byte
				if j.raw != nil {
					data = j.raw
				} else {
					out, err := eng.Render(j.layout, j.view)
					if err != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = fmt.Errorf("%s: %w", j.url, err)
						}
						mu.Unlock()
						continue
					}
					data = out
				}
				if err := b.write(outDir, rel, data); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				mu.Lock()
				if j.key != "" {
					next[rel] = j.key
				}
				files++
				rendered++
				mu.Unlock()
			}
		}()
	}
	for i := range jobs {
		idx <- i
	}
	close(idx)
	wg.Wait()

	if firstErr != nil {
		return 0, 0, 0, nil, firstErr
	}
	return files, rendered, skipped, next, nil
}

// Version 是构建产物的格式版本。
const Version = "1.0"

// write 写入输出文件；内容未变化时跳过，保留 mtime 便于浏览器缓存失效判断。
func (b *Builder) write(outDir, rel string, data []byte) error {
	full, rel, err := resolveOutputPath(outDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(full); err == nil && bytes.Equal(old, data) {
		b.markWritten(rel)
		return nil
	}
	// 临时文件 + Rename：预览服务器可能正在读这个文件，
	// 直接覆盖会让客户端拿到被截断的 HTML。
	if err := atomicWrite(full, data); err != nil {
		return err
	}
	b.markWritten(rel)
	return nil
}

// resolveOutputPath 将相对输出路径规范化，并同时校验词法路径与包含关系。
// 缓存命中时的 Stat 与实际写盘都必须走这里，避免缓存表成为逃逸校验的旁路。
func resolveOutputPath(outDir, rel string) (full, normalized string, err error) {
	slash := strings.ReplaceAll(rel, "\\", "/")
	if slash == "" || filepath.VolumeName(rel) != "" || (len(slash) >= 2 && slash[1] == ':') ||
		strings.HasPrefix(slash, "//") {
		return "", "", fmt.Errorf("输出路径 %q 必须是输出目录内的相对路径", rel)
	}
	// 兼容插件 API 的站点根相对写法（/feed.xml）；双斜杠 UNC 已在上面拒绝。
	slash = strings.TrimPrefix(slash, "/")
	if slash == "" || path.IsAbs(slash) {
		return "", "", fmt.Errorf("输出路径 %q 必须是输出目录内的相对路径", rel)
	}
	clean := path.Clean(slash)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "", fmt.Errorf("输出路径 %q 超出输出目录", rel)
	}
	full = filepath.Join(outDir, filepath.FromSlash(clean))
	contained, err := filepath.Rel(outDir, full)
	if err != nil {
		return "", "", fmt.Errorf("校验输出路径 %q: %w", rel, err)
	}
	if contained == ".." || strings.HasPrefix(contained, ".."+string(filepath.Separator)) || filepath.IsAbs(contained) {
		return "", "", fmt.Errorf("输出路径 %q 超出输出目录", rel)
	}
	return full, filepath.ToSlash(contained), nil
}

// markWritten 记录"本次构建产出了该文件"。
//
// 必须单独成方法并统一走 b.mu：renderSite 里的并行 worker 各自持有一把
// 局部的 mu（保护 files/rendered/next 这几个只在渲染循环内使用的变量），
// 曾经在那里直接写 b.written，于是同一个 map 被两把不同的锁保护——
// 万篇规模下会直接触发 "fatal error: concurrent map writes" 崩掉进程。
func (b *Builder) markWritten(rel string) {
	b.mu.Lock()
	b.written[rel] = true
	if b.inAfter {
		b.extras = append(b.extras, rel)
	}
	b.mu.Unlock()
}

// extrasSet 返回 afterBuild 产出的文件清单（去重后），随页面缓存一起落盘。
func (b *Builder) extrasSet() []string {
	if len(b.extras) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(b.extras))
	out := make([]string, 0, len(b.extras))
	for _, rel := range b.extras {
		if !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

func (b *Builder) copyThemeAssets(th *theme.Theme, outDir string) error {
	for _, rel := range th.AssetList {
		data, err := th.ReadAsset(rel)
		if err != nil {
			return err
		}
		if err := b.write(outDir, path.Join("assets", rel), data); err != nil {
			return err
		}
	}
	return nil
}

func (b *Builder) copyStatic(outDir string) error {
	src := b.Cfg.Abs(b.Root, b.Cfg.Build.StaticDir)
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return b.write(outDir, filepath.ToSlash(rel), data)
	})
}

// copyContentAssets 复制内容目录下的非 Markdown 附件（图片等），保留相对路径。
func (b *Builder) copyContentAssets(outDir string) error {
	src := b.Cfg.Abs(b.Root, b.Cfg.Build.ContentDir)
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".md", ".markdown":
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return b.write(outDir, filepath.ToSlash(rel), data)
	})
}

// ---------------------------------------------------------------------------
// 辅助函数
// ---------------------------------------------------------------------------

func pageURL(p *content.Post) string {
	rel := strings.TrimPrefix(filepath.ToSlash(p.RelPath), "pages/")
	rel = strings.TrimSuffix(rel, path.Ext(rel))
	if rel == "index" || rel == "" {
		return "/"
	}
	if p.Slug != "" {
		dir := path.Dir(rel)
		if dir == "." {
			rel = p.Slug
		} else {
			rel = path.Join(dir, p.Slug)
		}
	}
	return "/" + strings.Trim(rel, "/") + "/"
}

// outputPathFor 把站内 URL 映射为输出文件路径。
func outputPathFor(u string) string {
	u = strings.TrimPrefix(u, "/")
	if u == "" {
		return "index.html"
	}
	if path.Ext(u) != "" {
		return u
	}
	return strings.TrimSuffix(u, "/") + "/index.html"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func excerpt(p *content.Post) string {
	s := string(p.SummaryHTML)
	if s == "" {
		s = string(p.Content)
	}
	s = markdown.StripTagsPublic(s)
	if len([]rune(s)) > 120 {
		s = string([]rune(s)[:120]) + "…"
	}
	return s
}

// redirectHTML 生成别名跳转页；target 来自 front-matter，必须转义后再入模板。
func redirectHTML(target string) string {
	t := html.EscapeString(target)
	return `<!DOCTYPE html><html><head><meta charset="utf-8">` +
		`<meta http-equiv="refresh" content="0; url=` + t + `">` +
		`<link rel="canonical" href="` + t + `"></head>` +
		`<body>Redirecting to <a href="` + t + `">` + t + `</a></body></html>`
}

// YearGroup 是归档页的按年分组。
type YearGroup struct {
	Year  int             `json:"year"`
	Posts []*content.Post `json:"posts"`
}

func groupByYear(posts []*content.Post) []YearGroup {
	var out []YearGroup
	for _, p := range posts {
		y := p.DateParsed.Year()
		if len(out) == 0 || out[len(out)-1].Year != y {
			out = append(out, YearGroup{Year: y})
		}
		out[len(out)-1].Posts = append(out[len(out)-1].Posts, p)
	}
	return out
}

// distDrift 用一次"只看顶层目录"的检查兜住 prune 早退的漏网之鱼。
//
// needPrune 只回答"页面集合是否缩小"，它假设 dist 里的东西都是我们上次写的。
// 但插件、脚本、用户手动操作都可能往里塞文件，删掉一整个文章目录后
// dist/2020/ 这种顶层目录会整体成为垃圾。顶层条目只有十几个，
// 比对代价是微秒级；一旦发现多出来的顶层项就退回完整 prune。
func (b *Builder) distDrift(outDir string, pages map[string]string, extras []string) bool {
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return true
	}
	// 期望集合 = 本次真正写过的文件 ∪ 本次判为"命中、无需重写"的页面。
	// 漏掉后者会让热重载每次都判定漂移、每次都跑完整 prune——
	// 那正是 140 ms 的固定开销，也是"看起来省了其实没省"的典型。
	top := make(map[string]bool, len(b.written)+len(pages))
	add := func(rel string) {
		if i := strings.IndexByte(rel, '/'); i > 0 {
			top[rel[:i]] = true
		} else {
			top[rel] = true
		}
	}
	for rel := range b.written {
		add(rel)
	}
	for rel := range pages {
		add(rel)
	}
	for _, rel := range extras {
		add(rel)
	}
	for _, e := range entries {
		if !top[e.Name()] {
			return true
		}
	}
	return false
}

// prune 删除输出目录中本次构建未产出的文件，并自底向上清理空目录。
//
// 语义等价于"构建前清空"，但不会让未变化的文件被重写，
// 因此在开发服务器反复增量构建时仍能保持性能。
func (b *Builder) prune(outDir string, keepExtras []string) error {
	b.mu.Lock()
	written := make(map[string]bool, len(b.written)+len(keepExtras))
	for k := range b.written {
		written[k] = true
	}
	b.mu.Unlock()
	// afterBuild 尚未成功前，上一轮 extras 仍是可用产物，不能提前删除。
	for _, rel := range keepExtras {
		written[rel] = true
	}

	var dirs []string
	err := filepath.WalkDir(outDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != outDir {
				dirs = append(dirs, p)
			}
			return nil
		}
		rel, err := filepath.Rel(outDir, p)
		if err != nil {
			return nil
		}
		if written[filepath.ToSlash(rel)] {
			return nil
		}
		b.log("debug", "移除陈旧产物 "+filepath.ToSlash(rel))
		return os.Remove(p)
	})
	if err != nil {
		return err
	}
	// 逆序删除空目录（WalkDir 是深度优先，子目录排在父目录之前）
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // 非空目录会失败，忽略即可
	}
	return nil
}

// pruneStaleExtras 只删除上一轮记录、且本轮不再产出的插件文件。
// 普通页面和静态资源拥有更高优先级，即使路径曾与 extras 重叠也会保留。
func (b *Builder) pruneStaleExtras(outDir string, prevExtras, currentExtras []string) error {
	current := make(map[string]bool, len(currentExtras))
	for _, rel := range currentExtras {
		current[rel] = true
	}
	b.mu.Lock()
	written := make(map[string]bool, len(b.written))
	for rel := range b.written {
		written[rel] = true
	}
	b.mu.Unlock()

	for _, rel := range prevExtras {
		if current[rel] {
			continue
		}
		full, normalized, err := resolveOutputPath(outDir, rel)
		if err != nil {
			return err
		}
		if written[normalized] {
			continue
		}
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return err
		}
		// 与 prune 一样顺手清理由该产物留下的空目录，遇到非空目录即停止。
		for dir := filepath.Dir(full); dir != outDir; dir = filepath.Dir(dir) {
			if err := os.Remove(dir); err != nil {
				break
			}
		}
	}
	return nil
}

func markdownKey(cfg *config.Config) string {
	h := sha256.New()
	fmt.Fprintf(h, "v=%s|hl=%v|style=%s|paginate=%d|permalink=%s|lang=%s",
		Version, cfg.Build.Highlight, cfg.Build.HighlightStyle, cfg.Build.Paginate,
		cfg.Build.Permalink, cfg.Site.Language)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func pluginKey(reg *plugin.Registry, cfg *config.Config) string {
	h := sha256.New()
	list := reg.List()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	for _, d := range list {
		pc, enabled := reg.Enabled(d.Name)
		fmt.Fprintf(h, "%s:%v:%v|", d.Name, enabled, pc.Options)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
