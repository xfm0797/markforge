package content

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// SplitFrontMatter 拆分 YAML front-matter 与正文。
// 支持 --- 分隔符、文件开头的 UTF-8 BOM 以及前导空行。
func SplitFrontMatter(data []byte) (fm []byte, body []byte, err error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	// 允许文件以空行开头再出现 ---
	t := strings.TrimLeft(string(data), " \t\r\n")
	if !strings.HasPrefix(t, "---") {
		return nil, data, nil
	}
	if len(t) > 3 && t[3] != '\n' && t[3] != '\r' {
		// 例如 "---abc"，不是 front-matter，按普通正文处理
		return nil, data, nil
	}
	rest := strings.TrimPrefix(t[3:], "\r")
	rest = strings.TrimPrefix(rest, "\n")

	// 逐行查找结束分隔符（独占一行的 ---），并记录其结束位置。
	offset := 0
	for {
		nl := strings.IndexByte(rest[offset:], '\n')
		var line string
		if nl < 0 {
			line = rest[offset:]
		} else {
			line = rest[offset : offset+nl]
		}
		trimmed := strings.TrimRight(line, "\r")
		if trimmed == "---" || trimmed == "..." {
			fm = []byte(rest[:offset])
			end := offset + len(line)
			if end < len(rest) {
				end++ // 跳过换行符
			}
			// 与 Hexo 一致：去掉结束符后的空行
			body = []byte(strings.TrimLeft(rest[end:], "\r\n"))
			return fm, body, nil
		}
		if nl < 0 {
			break
		}
		offset += nl + 1
	}
	return nil, data, fmt.Errorf("front-matter 未闭合（缺少结束的 ---）")
}

// ParseFrontMatter 把 YAML 解析为强类型的 FrontMatter。
//
// 之所以不直接 Unmarshal 到结构体：真实世界的 front-matter 非常随意，
// 例如 tags 可能是字符串、逗号分隔串或数组，date 可能是 YAML timestamp，
// 这里做一次规范化，避免用户因为格式细节构建失败。
func ParseFrontMatter(data []byte) (FrontMatter, error) {
	fm := FrontMatter{Extra: map[string]any{}}
	if len(bytes.TrimSpace(data)) == 0 {
		return fm, nil
	}
	raw := map[string]any{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return fm, fmt.Errorf("front-matter YAML 解析失败: %w", err)
	}
	consumed := map[string]bool{}
	take := func(keys ...string) (any, bool) {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				consumed[k] = true
				return v, true
			}
		}
		return nil, false
	}

	if v, ok := take("title"); ok {
		fm.Title = toText(v)
	}
	if v, ok := take("date", "published", "pubDate"); ok {
		fm.Date = toDateString(v)
	}
	if v, ok := take("updated", "lastmod", "modified"); ok {
		fm.Updated = toDateString(v)
	}
	if v, ok := take("tags", "tag"); ok {
		fm.Tags = toStringSlice(v)
	}
	if v, ok := take("categories", "category"); ok {
		fm.Categories = toStringSlice(v)
	}
	if v, ok := take("draft"); ok {
		fm.Draft = toBool(v)
	}
	if v, ok := take("slug"); ok {
		fm.Slug = toText(v)
	}
	if v, ok := take("layout"); ok {
		fm.Layout = toText(v)
	}
	if v, ok := take("type"); ok {
		fm.Type = toText(v)
	}
	if v, ok := take("description", "desc"); ok {
		fm.Description = toText(v)
	}
	if v, ok := take("summary", "excerpt"); ok {
		fm.Summary = toText(v)
	}
	if v, ok := take("cover", "image"); ok {
		fm.Cover = toText(v)
	}
	if v, ok := take("weight", "order"); ok {
		fm.Weight = toInt(v)
	}
	if v, ok := take("toc"); ok {
		fm.TOC = toBool(v)
	}
	if v, ok := take("math"); ok {
		fm.Math = toBool(v)
	}
	if v, ok := take("aliases"); ok {
		fm.Aliases = toStringSlice(v)
	}
	if v, ok := take("lang", "language"); ok {
		fm.Lang = toText(v)
	}
	if v, ok := take("keywords"); ok {
		fm.Keywords = toStringSlice(v)
	}
	for k, v := range raw {
		if !consumed[k] {
			fm.Extra[k] = v
		}
	}
	return fm, nil
}

func toText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case time.Time:
		return t.Format("2006-01-02 15:04:05")
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, toText(e))
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprintf("%v", v)
	}
}

func toDateString(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Format("2006-01-02 15:04:05")
	case string:
		return strings.TrimSpace(t)
	default:
		return toText(v)
	}
}

func toBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(t))
		return b || strings.EqualFold(strings.TrimSpace(t), "yes") || strings.EqualFold(strings.TrimSpace(t), "on")
	case int:
		return t != 0
	case float64:
		return t != 0
	}
	return false
}

func toInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}

// toStringSlice 兼容 "a, b"、"a b"、[]string、[]any 等写法。
func toStringSlice(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		if strings.Contains(s, ",") {
			parts := strings.Split(s, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
			return out
		}
		return strings.Fields(s)
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s := strings.TrimSpace(toText(e)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// ParseFile 解析单个 Markdown 文件。
func ParseFile(absPath, root, contentDir string) (*Post, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	stat, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}
	fmBytes, bodyBytes, err := SplitFrontMatter(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", absPath, err)
	}
	fm, err := ParseFrontMatter(fmBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", absPath, err)
	}
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		rel = absPath
	}
	relContent, err := filepath.Rel(filepath.Join(root, contentDir), absPath)
	if err != nil {
		relContent = rel
	}
	p := &Post{
		SourcePath:  filepath.ToSlash(rel),
		RelPath:     filepath.ToSlash(relContent),
		FrontMatter: fm,
		Body:        string(bodyBytes),
		Raw:         data,
		ModTime:     stat.ModTime(),
		Hash:        Sha(data),
	}
	p.Kind = classify(relContent, fm)
	if p.Title == "" {
		p.Title = firstHeading(p.Body)
	}
	if p.Title == "" {
		p.Title = strings.TrimSuffix(path.Base(p.RelPath), path.Ext(p.RelPath))
	}
	if p.Date != "" {
		if t, err := ParseDate(p.Date); err == nil {
			p.DateParsed = t
		}
	}
	if p.DateParsed.IsZero() {
		if t, ok := dateFromFilename(path.Base(p.RelPath)); ok {
			p.DateParsed = t
		} else {
			p.DateParsed = stat.ModTime()
		}
	}
	if p.Updated != "" {
		if t, err := ParseDate(p.Updated); err == nil {
			_ = t
		}
	}
	p.WordCount = CountWords(p.Body)
	p.ReadMinutes = ReadingMinutes(p.WordCount)
	return p, nil
}

func classify(relContent string, fm FrontMatter) Kind {
	if fm.Type != "" {
		if strings.EqualFold(fm.Type, "page") {
			return KindPage
		}
		return KindPost
	}
	top := strings.Split(filepath.ToSlash(relContent), "/")[0]
	if top == "pages" {
		return KindPage
	}
	if top == "drafts" {
		return KindPost
	}
	return KindPost
}

// firstHeading 在正文中寻找第一个一级标题作为标题兜底。
func firstHeading(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

func dateFromFilename(name string) (time.Time, bool) {
	base := strings.TrimSuffix(name, path.Ext(name))
	if len(base) >= 10 && base[4] == '-' && base[7] == '-' {
		if t, err := time.ParseInLocation("2006-01-02", base[:10], time.Local); err == nil {
			return t, true
		}
	}
	if len(base) >= 8 && isAllDigits(base[:8]) {
		if t, err := time.ParseInLocation("20060102", base[:8], time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// LoadDir 递归扫描内容目录，返回文章列表（不做渲染）。
// LoadDir 扫描内容目录并解析全部 Markdown 文件。
//
// 万篇站点的热点之一在这里：串行 ReadFile + YAML 解析约 370 ms，
// 而解析是纯 CPU 工作，按核并行后降到几十毫秒。顺序仍是确定的
// （按 RelPath 排序），多个 worker 只负责"读+解析"，不改共享状态。
func LoadDir(root, contentDir string) ([]*Post, error) {
	base := filepath.Join(root, contentDir)
	var files []string
	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == base {
				return nil
			}
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}

	posts := make([]*Post, len(files))
	errs := make([]error, len(files))
	workers := runtime.NumCPU()
	if workers > len(files) {
		workers = len(files)
	}
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	jobs := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				posts[i], errs[i] = ParseFile(files[i], root, contentDir)
			}
		}()
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].RelPath < posts[j].RelPath })
	return posts, nil
}
