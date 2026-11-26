// Package content 定义站点的内容领域模型：文章、页面、分类法，以及
// Markdown 文件的 front-matter 解析与目录扫描。
//
// 该包不依赖渲染器，保持“领域模型”与“渲染实现”解耦：
// markdown 包依赖本包填充 Content/TOC 字段，反之不成立。
package content

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Kind 表示内容类型。
type Kind string

const (
	KindPost Kind = "post"
	KindPage Kind = "page"
)

// Heading 是目录（TOC）节点。
type Heading struct {
	Level    int        `json:"level"`
	ID       string     `json:"id"`
	Text     string     `json:"text"`
	Children []*Heading `json:"children,omitempty"`
}

// FrontMatter 是 YAML front-matter 的解析结果。
type FrontMatter struct {
	Title       string         `yaml:"title" json:"title"`
	Date        string         `yaml:"date" json:"date"`
	Updated     string         `yaml:"updated" json:"updated"`
	Tags        []string       `yaml:"tags" json:"tags"`
	Categories  []string       `yaml:"categories" json:"categories"`
	Draft       bool           `yaml:"draft" json:"draft"`
	Slug        string         `yaml:"slug" json:"slug"`
	Layout      string         `yaml:"layout" json:"layout"`
	Type        string         `yaml:"type" json:"type"`
	Description string         `yaml:"description" json:"description"`
	Summary     string         `yaml:"summary" json:"summary"`
	Cover       string         `yaml:"cover" json:"cover"`
	Weight      int            `yaml:"weight" json:"weight"`
	TOC         bool           `yaml:"toc" json:"toc"`
	Math        bool           `yaml:"math" json:"math"`
	Aliases     []string       `yaml:"aliases" json:"aliases"`
	Lang        string         `yaml:"lang" json:"lang"`
	Keywords    []string       `yaml:"keywords" json:"keywords"`
	Extra       map[string]any `yaml:",inline" json:"extra"`
}

// Post 是一篇文章或页面在内存中的完整表示。
type Post struct {
	// ---- 来源信息 ----
	SourcePath string `json:"sourcePath"` // 相对站点根，例如 content/posts/hello.md
	RelPath    string `json:"relPath"`    // 相对 content 目录
	Kind       Kind   `json:"kind"`
	FrontMatter
	// Body 是去掉 front-matter 后的 Markdown 原文。
	Body string `json:"-"`
	Raw  []byte `json:"-"`

	// ---- 渲染产物 ----
	Content     template.HTML `json:"content,omitempty"`
	SummaryHTML template.HTML `json:"summaryHTML,omitempty"`
	// Headings 是正文中的全部标题（原始层级），由 toc 插件裁剪为 TOC。
	Headings []*Heading `json:"-"`
	// TOC 是插件生成后的目录树（按配置的层级区间裁剪）。
	TOC         []*Heading `json:"toc,omitempty"`
	WordCount   int        `json:"wordCount"`
	ReadMinutes int        `json:"readMinutes"`
	Hash        string     `json:"hash"`

	// ---- 路由信息 ----
	URL        string `json:"url"`        // 站内绝对路径，以 / 开头、以 / 结尾
	OutputPath string `json:"outputPath"` // 相对输出目录，例如 2024/05/hello/index.html

	// ---- 元数据 ----
	ModTime time.Time `json:"modTime"`
	// DateParsed 是解析后的时间（Date 字段可能是非法字符串，这里做兜底）。
	DateParsed time.Time `json:"dateParsed"`
}

// HasTag 判断文章是否包含某个标签（大小写不敏感）。
func (p *Post) HasTag(tag string) bool {
	for _, t := range p.Tags {
		if strings.EqualFold(t, tag) {
			return true
		}
	}
	return false
}

// InCategory 判断文章是否属于某个分类。
func (p *Post) InCategory(cat string) bool {
	for _, c := range p.Categories {
		if strings.EqualFold(c, cat) {
			return true
		}
	}
	return false
}

// Sha 计算内容 SHA-256 短哈希（用于增量构建缓存）。
func Sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// CountWords 统计中英文混排字数：CJK 字符按字计，拉丁语按词计。
func CountWords(s string) int {
	var words, cjk int
	inWord := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			cjk++
			inWord = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if !inWord {
				words++
				inWord = true
			}
		default:
			inWord = false
		}
	}
	return words + cjk
}

// ReadingMinutes 按 300 词/分钟（中文约 400 字/分钟）估算阅读时长。
func ReadingMinutes(wordCount int) int {
	if wordCount <= 0 {
		return 1
	}
	m := (wordCount + 299) / 300
	if m < 1 {
		m = 1
	}
	return m
}

// BuildTOC 把扁平的标题列表转换为树形目录。
func BuildTOC(items []*Heading, minLevel, maxLevel int) []*Heading {
	if minLevel <= 0 {
		minLevel = 2
	}
	if maxLevel <= 0 || maxLevel < minLevel {
		maxLevel = 6
	}
	var roots []*Heading
	var stack []*Heading
	for _, h := range items {
		if h.Level < minLevel || h.Level > maxLevel {
			continue
		}
		node := &Heading{Level: h.Level, ID: h.ID, Text: h.Text}
		for len(stack) > 0 && stack[len(stack)-1].Level >= node.Level {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, node)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
		}
		stack = append(stack, node)
	}
	return roots
}

// Permalink 依据配置的模式生成文章 URL。
//
// 支持的占位符：
//
//	:year :month :day :hour :minute :second
//	:slug :title :filename :category :kind
func Permalink(p *Post, pattern string) string {
	if pattern == "" {
		pattern = "/:year/:month/:slug/"
	}
	d := p.DateParsed
	if d.IsZero() {
		d = p.ModTime
	}
	cat := ""
	if len(p.Categories) > 0 {
		cat = slugForPath(p.Categories[0])
	}
	repl := strings.NewReplacer(
		":year", d.Format("2006"),
		":month", d.Format("01"),
		":day", d.Format("02"),
		":hour", d.Format("15"),
		":minute", d.Format("04"),
		":second", d.Format("05"),
		":slug", p.EffectiveSlug(),
		":title", p.EffectiveSlug(),
		":filename", strings.TrimSuffix(path.Base(p.RelPath), path.Ext(p.RelPath)),
		":category", cat,
		":kind", string(p.Kind),
	)
	u := repl.Replace(pattern)
	u = path.Clean("/" + strings.TrimPrefix(u, "/"))
	// 页面默认无尾斜杠会与目录冲突，统一补斜杠。
	if !strings.HasSuffix(u, "/") {
		u += "/"
	}
	return u
}

// EffectiveSlug 返回最终使用的 slug。
func (p *Post) EffectiveSlug() string {
	if p.Slug != "" {
		return slugForPath(p.Slug)
	}
	base := strings.TrimSuffix(path.Base(p.RelPath), path.Ext(p.RelPath))
	// 去掉文件名中常见的日期前缀 2024-01-02- 或 20240102-
	if len(base) > 11 && base[4] == '-' && base[7] == '-' && base[10] == '-' {
		base = base[11:]
	} else if len(base) > 9 && isAllDigits(base[:8]) && base[8] == '-' {
		base = base[9:]
	}
	if base != "" {
		return slugForPath(base)
	}
	if p.Title != "" {
		return slugForPath(p.Title)
	}
	return "untitled"
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// slugForPath 是轻量 slug 化（避免 content 依赖 pkg/slug 造成概念割裂）。
func slugForPath(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	last := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			last = false
			continue
		}
		if !last && b.Len() > 0 {
			b.WriteByte('-')
			last = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// SortPosts 按日期倒序、权重升序排序。
func SortPosts(posts []*Post) {
	sort.SliceStable(posts, func(i, j int) bool {
		a, b := posts[i], posts[j]
		if a.Weight != b.Weight && (a.Weight != 0 || b.Weight != 0) {
			return a.Weight < b.Weight
		}
		if !a.DateParsed.Equal(b.DateParsed) {
			return a.DateParsed.After(b.DateParsed)
		}
		return a.RelPath < b.RelPath
	})
}

// ParseDate 兼容多种常见日期写法。
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("空日期")
	}
	layouts := []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
		"2006/01/02",
		"20060102",
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, nil
		}
	}
	// YAML 会把未加引号的日期解析成 time.Time，这里再兜底一次。
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && len(s) >= 10 {
		return time.Unix(n, 0), nil
	}
	return time.Time{}, fmt.Errorf("无法解析日期 %q", s)
}
