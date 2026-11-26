// Package site 组装模板所需的站点数据模型（首页、文章页、归档页、分类页共享）。
package site

import (
	"fmt"
	"html/template"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
)

// Taxonomy 表示一个标签或分类。
type Taxonomy struct {
	Name  string          `json:"name"`
	Slug  string          `json:"slug"`
	URL   string          `json:"url"`
	Count int             `json:"count"`
	Posts []*content.Post `json:"posts,omitempty"`
}

// Stats 是站点统计信息，用于仪表盘与页脚。
type Stats struct {
	Posts      int   `json:"posts"`
	Pages      int   `json:"pages"`
	Drafts     int   `json:"drafts"`
	Tags       int   `json:"tags"`
	Categories int   `json:"categories"`
	Words      int   `json:"words"`
	BuildMS    int64 `json:"buildMs"`
}

// Site 是全局站点数据，模板中通过 .Site 访问。
type Site struct {
	Title       string              `json:"title"`
	Subtitle    string              `json:"subtitle"`
	Description string              `json:"description"`
	BaseURL     string              `json:"baseURL"`
	Language    string              `json:"language"`
	Author      string              `json:"author"`
	Email       string              `json:"email"`
	Keywords    []string            `json:"keywords"`
	Timezone    string              `json:"timezone"`
	Logo        string              `json:"logo"`
	Favicon     string              `json:"favicon"`
	Footer      string              `json:"footer"`
	Params      map[string]any      `json:"params"`
	Menus       []config.MenuConfig `json:"menus"`

	Posts      []*content.Post `json:"posts"`
	Pages      []*content.Post `json:"pages"`
	Tags       []*Taxonomy     `json:"tags"`
	Categories []*Taxonomy     `json:"categories"`

	ThemeName   string         `json:"themeName"`
	ThemeParams map[string]any `json:"themeParams"`
	BuildTime   time.Time      `json:"buildTime"`
	Stats       Stats          `json:"stats"`
	// DraftMode 为 true 时模板可显示“草稿预览”水印。
	DraftMode bool `json:"draftMode"`
}

// View 是单次页面渲染的数据上下文。
type View struct {
	Site        *Site           `json:"site"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Content     template.HTML   `json:"-"`
	Post        *content.Post   `json:"post,omitempty"`
	Posts       []*content.Post `json:"posts,omitempty"`
	Taxonomy    *Taxonomy       `json:"taxonomy,omitempty"`
	Paginator   *Paginator      `json:"paginator,omitempty"`
	Kind        string          `json:"kind"`
	Permalink   string          `json:"permalink"`
	// OGImage 供社交卡片使用。
	OGImage string         `json:"ogImage,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// IsHome / IsPost / ... 便于模板中直接写 {{ if .IsHome }}。
func (v *View) IsHome() bool     { return v.Kind == "home" }
func (v *View) IsPost() bool     { return v.Kind == "post" }
func (v *View) IsPage() bool     { return v.Kind == "page" }
func (v *View) IsArchive() bool  { return v.Kind == "archive" }
func (v *View) IsTaxonomy() bool { return v.Kind == "taxonomy" }
func (v *View) Is404() bool      { return v.Kind == "404" }

// PagerLink 是分页器中的一个页码链接。
type PagerLink struct {
	Num    int    `json:"num"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// Paginator 描述分页状态。
type Paginator struct {
	Page       int         `json:"page"`
	TotalPages int         `json:"totalPages"`
	TotalItems int         `json:"totalItems"`
	PerPage    int         `json:"perPage"`
	PrevURL    string      `json:"prevURL"`
	NextURL    string      `json:"nextURL"`
	FirstURL   string      `json:"firstURL"`
	LastURL    string      `json:"lastURL"`
	Pages      []PagerLink `json:"pages"`
	HasPrev    bool        `json:"hasPrev"`
	HasNext    bool        `json:"hasNext"`
}

// New 用配置与已渲染的文章构造站点数据。
func New(cfg *config.Config, posts, pages []*content.Post, themeParams map[string]any) *Site {
	s := &Site{
		Title:       cfg.Site.Title,
		Subtitle:    cfg.Site.Subtitle,
		Description: cfg.Site.Description,
		BaseURL:     cfg.Site.BaseURL,
		Language:    cfg.Site.Language,
		Author:      cfg.Site.Author,
		Email:       cfg.Site.Email,
		Keywords:    cfg.Site.Keywords,
		Timezone:    cfg.Site.Timezone,
		Logo:        cfg.Site.Logo,
		Favicon:     cfg.Site.Favicon,
		Footer:      cfg.Site.Footer,
		Params:      cfg.Params,
		Menus:       cfg.Menus,
		Posts:       posts,
		Pages:       pages,
		ThemeName:   cfg.Theme.Name,
		ThemeParams: themeParams,
		BuildTime:   time.Now(),
	}
	s.Tags = BuildTaxonomies(posts, "tags", "/tags/")
	s.Categories = BuildTaxonomies(posts, "categories", "/categories/")
	s.Stats = Stats{
		Posts:      len(posts),
		Pages:      len(pages),
		Tags:       len(s.Tags),
		Categories: len(s.Categories),
	}
	for _, p := range posts {
		s.Stats.Words += p.WordCount
		if p.Draft {
			s.Stats.Drafts++
		}
	}
	return s
}

// BuildTaxonomies 汇总标签/分类并按文章数倒序排列。
func BuildTaxonomies(posts []*content.Post, kind, prefix string) []*Taxonomy {
	index := map[string]*Taxonomy{}
	order := []string{}
	for _, p := range posts {
		var names []string
		if kind == "tags" {
			names = p.Tags
		} else {
			names = p.Categories
		}
		for _, n := range names {
			slug := Slugify(n)
			if slug == "" {
				continue
			}
			t, ok := index[slug]
			if !ok {
				t = &Taxonomy{Name: n, Slug: slug, URL: prefix + slug + "/"}
				index[slug] = t
				order = append(order, slug)
			}
			t.Posts = append(t.Posts, p)
			t.Count = len(t.Posts)
		}
	}
	out := make([]*Taxonomy, 0, len(order))
	for _, slug := range order {
		out = append(out, index[slug])
	}
	// 数量降序、名称升序
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			if out[j].Count > out[j-1].Count ||
				(out[j].Count == out[j-1].Count && out[j].Name < out[j-1].Name) {
				out[j], out[j-1] = out[j-1], out[j]
			} else {
				break
			}
		}
	}
	return out
}

// Paginate 生成分页信息。baseURL 形如 "/" 或 "/page/"，第二页起为 "/page/2/"。
func Paginate(items []*content.Post, page, perPage int, baseURL string) *Paginator {
	if perPage < 1 {
		perPage = 10
	}
	total := len(items)
	totalPages := (total + perPage - 1) / perPage
	if totalPages == 0 {
		totalPages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	pageURL := func(n int) string {
		if n <= 1 {
			return baseURL
		}
		if baseURL == "/" {
			return fmt.Sprintf("/page/%d/", n)
		}
		return fmt.Sprintf("%spage/%d/", ensureSlash(baseURL), n)
	}
	p := &Paginator{
		Page:       page,
		TotalPages: totalPages,
		TotalItems: total,
		PerPage:    perPage,
		FirstURL:   pageURL(1),
		LastURL:    pageURL(totalPages),
		HasPrev:    page > 1,
		HasNext:    page < totalPages,
	}
	if p.HasPrev {
		p.PrevURL = pageURL(page - 1)
	}
	if p.HasNext {
		p.NextURL = pageURL(page + 1)
	}
	// 最多显示 7 个页码
	start, end := page-3, page+3
	if start < 1 {
		start, end = 1, min(7, totalPages)
	}
	if end > totalPages {
		start, end = max(1, totalPages-6), totalPages
	}
	for i := start; i <= end; i++ {
		p.Pages = append(p.Pages, PagerLink{Num: i, URL: pageURL(i), Active: i == page})
	}
	return p
}

func ensureSlash(s string) string {
	if len(s) > 0 && s[len(s)-1] == '/' {
		return s
	}
	return s + "/"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Slugify 与 content.Permalink 保持一致的 slug 规则。
func Slugify(s string) string {
	out := ""
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out += string(r)
			lastDash = false
		case r >= 'A' && r <= 'Z':
			out += string(r + 32)
			lastDash = false
		case r > 127:
			// 保留 CJK 等 Unicode 字母，便于中文标签
			out += string(r)
			lastDash = false
		default:
			if !lastDash && out != "" {
				out += "-"
				lastDash = true
			}
		}
	}
	if out == "" {
		return "item"
	}
	return out
}
