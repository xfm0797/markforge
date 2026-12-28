package build

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/site"
	"github.com/markforge/markforge/internal/theme"
)

// 页面级渲染缓存（模板层增量）。
//
// 为什么需要它：万篇文章的站点，一次完整构建要执行 1.1 万次模板；
// 而用户改一个错别字触发的热重载，在页面级缓存之前同样要跑 1.1 万次
// （实测 2.1 s，与全量重建无异）。模板执行是纯函数——相同输入必得相同
// HTML——因此可以给每个页面算一个"渲染输入指纹"，指纹不变就跳过渲染
// 与写盘比较这两件事。
//
// 这是依赖图的一种实现形式：不做符号级的依赖分析，而是把该页渲染时
// **实际读到的数据**全部哈希进指纹。代价是稍多哈希计算，收益是不必维护
// 一张容易算错的依赖边表——漏依赖导致的"页面不更新"是生产事故，
// 而多算几个字段只会慢一点点。
type renderCache struct {
	Version int               `json:"version"`
	SiteKey string            `json:"siteKey"` // 诊断用：站点级输入变化会让所有指纹失效
	Pages   map[string]string `json:"pages"`   // 输出路径 -> 指纹
	// Extras 记录上次 afterBuild 钩子吐出的产物（rss.xml、sitemap.xml、search.json……）。
	// 它们不由页面渲染产生，却实实在在躺在 dist 里；不记下来，下一次构建的
	// "输出目录是否被外部污染"判定就会把它们当成外来文件，从而永远判脏。
	Extras []string `json:"extras,omitempty"`
}

const renderCacheVersion = 2

func newRenderCache() *renderCache {
	return &renderCache{Version: renderCacheVersion, Pages: map[string]string{}}
}

func loadRenderCache(path string) *renderCache {
	data, err := os.ReadFile(path)
	if err != nil {
		return newRenderCache()
	}
	var rc renderCache
	if err := json.Unmarshal(data, &rc); err != nil || rc.Version != renderCacheVersion {
		return newRenderCache()
	}
	if rc.Pages == nil {
		rc.Pages = map[string]string{}
	}
	return &rc
}

// samePages 判断两份页面指纹表是否完全一致（用于跳过无意义的落盘）。
func samePages(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func saveRenderCache(path string, rc *renderCache) error {
	if rc == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(rc)
	if err != nil {
		return err
	}
	return atomicWrite(path, data)
}

// 指纹计算。
//
// siteKey 覆盖所有"全站共用"的渲染输入：站点元信息、菜单、主题参数、
// 主题模板与资源、分页与永久链接规则、代码高亮设置、插件集合。
// 任何一项变化 → 所有页面指纹失效 → 自动退化为全量渲染。
func siteKey(cfg *config.Config, th *theme.Theme, params map[string]any, pluginKey string, draftMode bool) string {
	type fp struct {
		V              string
		Theme          string
		ThemeHash      string
		ThemeParams    map[string]any
		Site           config.SiteConfig
		Menus          []config.MenuConfig
		Params         map[string]any
		Permalink      string
		Paginate       int
		Highlight      bool
		HighlightStyle string
		PluginKey      string
		DraftMode      bool
	}
	data, _ := json.Marshal(fp{
		V:              "p1", // 模板层行为版本：改了渲染语义就 +1
		Theme:          cfg.Theme.Name,
		ThemeHash:      th.Hash,
		ThemeParams:    params,
		Site:           cfg.Site,
		Menus:          cfg.Menus,
		Params:         cfg.Params,
		Permalink:      cfg.Build.Permalink,
		Paginate:       cfg.Build.Paginate,
		Highlight:      cfg.Build.Highlight,
		HighlightStyle: cfg.Build.HighlightStyle,
		PluginKey:      pluginKey,
		DraftMode:      draftMode,
	})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// statsFingerprint 覆盖"站点级聚合数据"（篇数、字数、分类数……）。
//
// 首页与归档页会渲染 {{ .Site.Stats.Words }} 这类聚合值，而它随任何一篇文章的
// 正文字数变化。聚合值不进指纹，就会出现"改了文章，首页字数还是旧值"——
// 这正是等价性测试（TestIncrementalEquivalence）在 page/12 上抓到的过期页面。
//
// BuildMS 被排除：它是每次构建都变的调试信息，进指纹等于让缓存永久失效。
func statsFingerprint(st site.Stats) string {
	return pageFingerprint("stats",
		strconv.Itoa(st.Posts),
		strconv.Itoa(st.Pages),
		strconv.Itoa(st.Drafts),
		strconv.Itoa(st.Tags),
		strconv.Itoa(st.Categories),
		strconv.Itoa(st.Words),
	)
}

// pageFingerprint 把若干字符串折成一个短指纹。
// 分隔符用 \x00，避免 "ab"+"c" 与 "a"+"bc" 撞车。
func pageFingerprint(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = io.WriteString(h, p)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// postFingerprint 是单篇文章的渲染输入指纹。
//
// Hash 已覆盖源文件全文（front-matter + 正文），改标题、日期、正文都会变；
// 其余字段显式列出是为了防止 Hash 语义将来变化时静默漏算。
func postFingerprint(p *content.Post) string {
	return pageFingerprint("post",
		p.Hash,
		p.Title,
		p.Date,
		p.URL,
		p.Description,
		p.Cover,
		p.Layout,
		strconv.Itoa(p.Weight),
		joinNonEmpty(p.Tags),
		joinNonEmpty(p.Categories),
	)
}

// postsFingerprint 按顺序折叠一组文章：顺序本身也影响渲染结果
// （列表、上一篇/下一篇、归档分组），所以不能用可交换的哈希。
//
// fps 是预先算好的"文章 → 指纹"表：同一篇文章会出现在文章页、首页分页、
// 归档、标签页与相邻文章的上下篇里，算 5 次 sha256 纯属浪费。
func postsFingerprint(fps map[*content.Post]string, list []*content.Post) string {
	h := sha256.New()
	for _, p := range list {
		_, _ = io.WriteString(h, fps[p])
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func joinNonEmpty(items []string) string {
	out := ""
	for _, s := range items {
		out += s + "\x1f"
	}
	return out
}

// atomicWrite 先写临时文件再 rename，避免进程被杀时留下半个 JSON，
// 也避免预览服务器正好读到写了一半的文件。
func atomicWrite(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mf-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	// CreateTemp 默认 0600，产物需要能被静态服务器与部署进程读取。
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// needPrune 判断是否还需要遍历输出目录清理陈旧文件。
//
// 只有当上次渲染过的某个页面在本次集合里消失时才需要——那时它的产物
// 还躺在 dist 里。集合不变或只新增，就没有可删的东西。
func needPrune(prev, next map[string]string) bool {
	if len(prev) == 0 {
		return true // 首次构建（或不信任缓存），按保守策略全量清理
	}
	if len(next) < len(prev) {
		return true
	}
	for k := range prev {
		if _, ok := next[k]; !ok {
			return true
		}
	}
	return false
}
