package plugin

import (
	"fmt"
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/markdown"
)

// registerBuiltins 注册所有内置插件。
//
// 内置插件以 Go 闭包实现，直接操作构建上下文，零序列化开销。
func (r *Registry) registerBuiltins() {
	r.Register(&Descriptor{
		Name:        "toc",
		DisplayName: "文章目录",
		Version:     "1.0.0",
		Description: "从标题层级自动生成文章目录（TOC），主题通过 .Post.TOC 使用。",
		Author:      "MarkForge",
		Priority:    10,
		Options: []Option{
			{Key: "minLevel", Label: "最小标题层级", Type: "number", Default: 2},
			{Key: "maxLevel", Label: "最大标题层级", Type: "number", Default: 4},
		},
		BeforeBuild: func(ctx *BuildContext) error {
			if _, ok := r.Enabled("toc"); !ok {
				return nil
			}
			opts := r.Options("toc")
			minL := OptInt(opts, "minLevel", 2)
			maxL := OptInt(opts, "maxLevel", 4)
			for _, p := range ctx.Posts {
				if p.Kind == content.KindPage {
					continue
				}
				p.TOC = content.BuildTOC(p.Headings, minL, maxL)
			}
			return nil
		},
	})

	r.Register(&Descriptor{
		Name:        "reading-time",
		DisplayName: "阅读时长",
		Version:     "1.0.0",
		Description: "按字数估算阅读时间，写入 .Post.ReadMinutes 供主题显示。",
		Author:      "MarkForge",
		Priority:    20,
		Options: []Option{
			{Key: "wordsPerMinute", Label: "每分钟阅读字数", Type: "number", Default: 300},
		},
		BeforeBuild: func(ctx *BuildContext) error {
			if _, ok := r.Enabled("reading-time"); !ok {
				return nil
			}
			wpm := OptInt(r.Options("reading-time"), "wordsPerMinute", 300)
			if wpm <= 0 {
				wpm = 300
			}
			for _, p := range ctx.Posts {
				m := (p.WordCount + wpm - 1) / wpm
				if m < 1 {
					m = 1
				}
				p.ReadMinutes = m
			}
			return nil
		},
	})

	r.Register(&Descriptor{
		Name:        "sitemap",
		DisplayName: "Sitemap",
		Version:     "1.0.0",
		Description: "生成 sitemap.xml，便于搜索引擎收录。",
		Author:      "MarkForge",
		Priority:    80,
		AfterBuild: func(ctx *BuildContext) error {
			if _, ok := r.Enabled("sitemap"); !ok {
				return nil
			}
			if ctx.Site == nil {
				return nil
			}
			base := strings.TrimSuffix(ctx.Config.Site.BaseURL, "/")
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
			b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
			add := func(loc string, lastmod time.Time) {
				if loc == "" {
					return
				}
				b.WriteString("  <url><loc>" + xmlEscape(base+loc) + "</loc>")
				if !lastmod.IsZero() {
					b.WriteString("<lastmod>" + lastmod.Format("2006-01-02") + "</lastmod>")
				}
				b.WriteString("</url>\n")
			}
			add("/", ctx.Site.BuildTime)
			for _, p := range ctx.Site.Posts {
				add(p.URL, p.DateParsed)
			}
			for _, p := range ctx.Site.Pages {
				add(p.URL, p.DateParsed)
			}
			for _, t := range ctx.Site.Tags {
				add(t.URL, ctx.Site.BuildTime)
			}
			for _, t := range ctx.Site.Categories {
				add(t.URL, ctx.Site.BuildTime)
			}
			b.WriteString("</urlset>\n")
			return ctx.WriteFile("sitemap.xml", []byte(b.String()))
		},
	})

	r.Register(&Descriptor{
		Name:        "rss",
		DisplayName: "RSS 订阅",
		Version:     "1.0.0",
		Description: "生成 rss.xml（RSS 2.0），包含最近 20 篇文章全文。",
		Author:      "MarkForge",
		Priority:    81,
		Options: []Option{
			{Key: "limit", Label: "文章数量", Type: "number", Default: 20},
		},
		AfterBuild: func(ctx *BuildContext) error {
			if _, ok := r.Enabled("rss"); !ok {
				return nil
			}
			if ctx.Site == nil {
				return nil
			}
			limit := OptInt(r.Options("rss"), "limit", 20)
			if limit <= 0 {
				limit = 20
			}
			base := strings.TrimSuffix(ctx.Config.Site.BaseURL, "/")
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
			b.WriteString(`<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">` + "\n<channel>\n")
			b.WriteString("  <title>" + xmlEscape(ctx.Site.Title) + "</title>\n")
			b.WriteString("  <link>" + xmlEscape(base+"/") + "</link>\n")
			b.WriteString("  <description>" + xmlEscape(ctx.Site.Description) + "</description>\n")
			b.WriteString("  <language>" + xmlEscape(ctx.Site.Language) + "</language>\n")
			b.WriteString("  <lastBuildDate>" + ctx.Site.BuildTime.Format(time.RFC1123Z) + "</lastBuildDate>\n")
			b.WriteString("  <atom:link href=\"" + xmlEscape(base+"/rss.xml") + "\" rel=\"self\" type=\"application/rss+xml\"/>\n")
			n := 0
			for _, p := range ctx.Site.Posts {
				if p.Draft || n >= limit {
					continue
				}
				link := base + p.URL
				b.WriteString("  <item>\n")
				b.WriteString("    <title>" + xmlEscape(p.Title) + "</title>\n")
				b.WriteString("    <link>" + xmlEscape(link) + "</link>\n")
				b.WriteString("    <guid isPermaLink=\"true\">" + xmlEscape(link) + "</guid>\n")
				b.WriteString("    <pubDate>" + p.DateParsed.Format(time.RFC1123Z) + "</pubDate>\n")
				for _, t := range p.Tags {
					b.WriteString("    <category>" + xmlEscape(t) + "</category>\n")
				}
				b.WriteString("    <description><![CDATA[" + cdataSafe(string(p.Content)) + "]]></description>\n")
				b.WriteString("  </item>\n")
				n++
			}
			b.WriteString("</channel>\n</rss>\n")
			return ctx.WriteFile("rss.xml", []byte(b.String()))
		},
	})

	r.Register(&Descriptor{
		Name:        "external-links",
		DisplayName: "外链优化",
		Version:     "1.0.0",
		Description: "为站外链接自动添加 target=\"_blank\" 与 rel=\"noopener noreferrer\"。",
		Author:      "MarkForge",
		Priority:    50,
		TransformHTML: func(ctx *PageContext) error {
			if _, ok := r.Enabled("external-links"); !ok {
				return nil
			}
			host := ""
			if u, err := url.Parse(ctx.Config.Site.BaseURL); err == nil {
				host = u.Host
			}
			ctx.HTML = addExternalLinkAttrs(ctx.HTML, host)
			return nil
		},
	})

	// 内置短代码：以插件形式提供，用户可在配置中禁用。
	r.Register(&Descriptor{
		Name:        "shortcodes",
		DisplayName: "内置短代码",
		Version:     "1.0.0",
		Description: "提供 notice / figure / youtube / badge 等短代码。",
		Author:      "MarkForge",
		Priority:    5,
		Shortcodes: map[string]markdown.ShortcodeFunc{
			"notice":  shortcodeNotice,
			"figure":  shortcodeFigure,
			"youtube": shortcodeYouTube,
			"badge":   shortcodeBadge,
		},
	})
}

var (
	anchorRe = regexp.MustCompile(`(?i)<a\s+([^>]*?)>`)
	hrefRe   = regexp.MustCompile(`(?i)href\s*=\s*"([^"]*)"`)
)

func addExternalLinkAttrs(html, selfHost string) string {
	return anchorRe.ReplaceAllStringFunc(html, func(tag string) string {
		lower := strings.ToLower(tag)
		if strings.Contains(lower, `target=`) || strings.Contains(lower, `rel=`) {
			return tag
		}
		m := hrefRe.FindStringSubmatch(tag)
		if len(m) < 2 {
			return tag
		}
		href := m[1]
		if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
			return tag
		}
		if selfHost != "" {
			if u, err := url.Parse(href); err == nil && u.Host == selfHost {
				return tag
			}
		}
		return strings.TrimSuffix(tag, ">") + ` target="_blank" rel="noopener noreferrer">`
	})
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

func cdataSafe(s string) string {
	return strings.ReplaceAll(s, "]]>", "]]&gt;")
}

// ---------------------------------------------------------------------------
// 内置短代码实现
// ---------------------------------------------------------------------------

func shortcodeNotice(ctx *markdown.ShortcodeContext) (template.HTML, error) {
	kind := ctx.Params["type"]
	if kind == "" {
		kind = "info"
	}
	switch kind {
	case "info", "tip", "warn", "warning", "danger", "note":
	default:
		kind = "info"
	}
	title := ctx.Params["title"]
	inner := ctx.Inner
	var body template.HTML
	if ctx.RenderMarkdown != nil && strings.TrimSpace(inner) != "" {
		h, err := ctx.RenderMarkdown(inner)
		if err != nil {
			return "", err
		}
		body = h
	} else {
		body = template.HTML(template.HTMLEscapeString(inner))
	}
	head := ""
	if title != "" {
		head = `<p class="notice-title">` + template.HTMLEscapeString(title) + `</p>`
	}
	return template.HTML(fmt.Sprintf(`<div class="notice notice-%s">%s%s</div>`, kind, head, body)), nil
}

func shortcodeFigure(ctx *markdown.ShortcodeContext) (template.HTML, error) {
	src := ctx.Params["src"]
	if src == "" {
		src = ctx.Params["0"]
	}
	if src == "" {
		return "", fmt.Errorf("figure 短代码缺少 src 参数")
	}
	alt := ctx.Params["alt"]
	caption := ctx.Params["caption"]
	out := `<figure class="mf-figure"><img src="` + template.HTMLEscapeString(src) + `" alt="` + template.HTMLEscapeString(alt) + `" loading="lazy">`
	if caption != "" {
		out += `<figcaption>` + template.HTMLEscapeString(caption) + `</figcaption>`
	}
	out += `</figure>`
	return template.HTML(out), nil
}

func shortcodeYouTube(ctx *markdown.ShortcodeContext) (template.HTML, error) {
	id := ctx.Params["id"]
	if id == "" {
		id = ctx.Params["0"]
	}
	if id == "" {
		return "", fmt.Errorf("youtube 短代码缺少 id 参数")
	}
	return template.HTML(`<div class="mf-video"><iframe src="https://www.youtube-nocookie.com/embed/` +
		template.HTMLEscapeString(id) + `" title="YouTube video" loading="lazy" allowfullscreen></iframe></div>`), nil
}

func shortcodeBadge(ctx *markdown.ShortcodeContext) (template.HTML, error) {
	text := ctx.Params["text"]
	if text == "" {
		text = ctx.Params["0"]
	}
	color := ctx.Params["color"]
	style := ""
	if color != "" {
		style = ` style="background:` + template.HTMLEscapeString(color) + `"`
	}
	return template.HTML(`<span class="mf-badge"` + style + `>` + template.HTMLEscapeString(text) + `</span>`), nil
}
