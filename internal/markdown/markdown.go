// Package markdown 把 Markdown 源码渲染为 HTML。
//
// 能力：
//   - CommonMark + GFM（表格、任务列表、删除线、自动链接）
//   - 脚注、定义列表
//   - 标题自动锚点，并输出结构化 TOC
//   - 代码块语法高亮（chroma，构建期内联样式，无需前端 JS）
//   - 数学公式（$...$ / $$...$$），输出 KaTeX 可识别的定界符
//   - 短代码（{{< name >}}...{{< /name >}}），由插件系统提供实现
package markdown

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/markforge/markforge/internal/content"
)

// Options 控制渲染行为。
type Options struct {
	Highlight      bool
	HighlightStyle string
	// Unsafe 允许原始 HTML（默认开启，便于 Markdown 中嵌入 <iframe> 等）。
	Unsafe bool
	// Math 开启数学公式解析。
	Math bool
}

// Result 是一次渲染的输出。
type Result struct {
	HTML     template.HTML
	Summary  template.HTML
	Headings []*content.Heading
}

// Renderer 是可并发复用的 Markdown 渲染器。
type Renderer struct {
	md       goldmark.Markdown
	cr       *codeRenderer
	opts     Options
	style    *chroma.Style
	styleErr error
}

// 全局缓存：chroma 的 style/lexer 查找有开销，且渲染器本身线程安全。
var (
	rendererCache sync.Map // key: options 字符串
)

// New 创建一个渲染器（相同参数会复用实例）。
func New(opts Options) *Renderer {
	if opts.HighlightStyle == "" {
		opts.HighlightStyle = "github"
	}
	key := fmt.Sprintf("%v|%s|%v|%v", opts.Highlight, opts.HighlightStyle, opts.Unsafe, opts.Math)
	if v, ok := rendererCache.Load(key); ok {
		return v.(*Renderer)
	}
	r := &Renderer{opts: opts}
	r.style = styles.Get(opts.HighlightStyle)
	if r.style == nil {
		r.style = styles.Get("github")
	}
	if r.style == nil {
		r.style = styles.Fallback
	}
	r.cr = &codeRenderer{enabled: opts.Highlight, style: r.style}

	exts := []goldmark.Extender{
		extension.GFM,
		extension.Footnote,
		extension.DefinitionList,
	}
	if opts.Math {
		exts = append(exts, &mathExt{})
	}
	// 裸 HTML 渲染器：Unsafe 打开才允许原样输出，否则转义。
	// 注意这里只能构造一次 renderer —— 若两次 WithRendererOptions 叠加，
	// 后面的会整体替换前面的，导致 Unsafe 开关失效。
	var htmlRenderer renderer.NodeRenderer
	if opts.Unsafe {
		htmlRenderer = html.NewRenderer(html.WithUnsafe())
	} else {
		htmlRenderer = html.NewRenderer()
	}
	mdOpts := []goldmark.Option{
		goldmark.WithExtensions(exts...),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(
			util.Prioritized(r.cr, 100),
			util.Prioritized(htmlRenderer, 500),
		)),
	}
	r.md = goldmark.New(mdOpts...)
	rendererCache.Store(key, r)
	return r
}

// maxShortcodeDepth 限制短代码内部再次渲染 Markdown 的递归深度，
// 防止 {{< note >}} 彼此嵌套时无限递归爆栈。
const maxShortcodeDepth = 8

// Render 渲染正文。blockShortcodes 由调用方（构建管线）注入，可为 nil。
func (r *Renderer) Render(src string, sc ShortcodeRegistry) (Result, error) {
	return r.render(src, sc, 0)
}

func (r *Renderer) render(src string, sc ShortcodeRegistry, depth int) (Result, error) {
	if depth > maxShortcodeDepth {
		return Result{}, fmt.Errorf("短代码嵌套超过 %d 层，请检查是否出现自引用", maxShortcodeDepth)
	}
	src, mathBlocks := extractMathBlocks(src)
	expanded, scOut, err := expandShortcodes(src, sc, r.renderFragment(sc, depth))
	if err != nil {
		return Result{}, err
	}
	src = expanded

	var buf bytes.Buffer
	doc := r.md.Parser().Parse(text.NewReader([]byte(src)))
	if err := r.md.Renderer().Render(&buf, []byte(src), doc); err != nil {
		return Result{}, err
	}
	out := buf.String()
	if len(mathBlocks) > 0 {
		out = restoreMathBlocks(out, mathBlocks)
	}
	out = restoreShortcodes(out, scOut)

	res := Result{
		HTML:     template.HTML(out),
		Headings: collectHeadings(doc, []byte(src)),
	}
	// 摘要：优先 <!--more--> 之前的内容，否则取第一段。
	if idx := strings.Index(src, "<!--more-->"); idx >= 0 {
		var sbuf bytes.Buffer
		sub := src[:idx]
		if err := r.md.Convert([]byte(sub), &sbuf); err != nil {
			return Result{}, err
		}
		res.Summary = template.HTML(sbuf.String())
	}
	return res, nil
}

// renderFragment 供短代码内部渲染 Markdown 片段（例如 note 短代码）。
func (r *Renderer) renderFragment(sc ShortcodeRegistry, depth int) func(string) (template.HTML, error) {
	return func(src string) (template.HTML, error) {
		res, err := r.render(src, sc, depth+1)
		if err != nil {
			return "", err
		}
		return res.HTML, nil
	}
}

// RenderString 是只关心 HTML 的便捷方法。
func (r *Renderer) RenderString(src string, sc ShortcodeRegistry) (string, error) {
	res, err := r.Render(src, sc)
	if err != nil {
		return "", err
	}
	return string(res.HTML), nil
}

// collectHeadings 遍历 AST 提取标题（包含自动生成的 id）。
func collectHeadings(doc ast.Node, src []byte) []*content.Heading {
	var out []*content.Heading
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		h, ok := n.(*ast.Heading)
		if !ok {
			return ast.WalkContinue, nil
		}
		id := ""
		if v, ok := h.AttributeString("id"); ok {
			if b, ok := v.([]byte); ok {
				id = string(b)
			} else if s, ok := v.(string); ok {
				id = s
			}
		}
		out = append(out, &content.Heading{
			Level: h.Level,
			ID:    id,
			Text:  plainText(h, src),
		})
		return ast.WalkSkipChildren, nil
	})
	return out
}

// plainText 提取节点中的纯文本（用于 TOC 标题，去掉行内代码/强调标记）。
func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			switch t := c.(type) {
			case *ast.Text:
				b.Write(t.Segment.Value(src))
			case *ast.String:
				b.Write(t.Value)
			case *ast.AutoLink:
				b.Write(t.URL(src))
			case *ast.CodeSpan:
				// CodeSpan 的文本在子 Text 节点里，递归即可。
				walk(c)
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}

// SummaryOf 在没有 <!--more--> 时，从 HTML 中截取第一段作为摘要。
func SummaryOf(renderedHTML template.HTML, maxRunes int) template.HTML {
	s := string(renderedHTML)
	start := strings.Index(s, "<p>")
	if start < 0 {
		return ""
	}
	end := strings.Index(s[start:], "</p>")
	if end < 0 {
		return ""
	}
	para := s[start : start+end+4]
	plain := stripTags(para)
	if maxRunes > 0 && len([]rune(plain)) > maxRunes {
		plain = string([]rune(plain)[:maxRunes]) + "…"
	}
	return template.HTML(template.HTMLEscapeString(plain))
}

// StripTagsPublic 是 stripTags 的导出版本，供构建管线生成摘要。
func StripTagsPublic(s string) string { return stripTags(s) }

func stripTags(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '<':
			depth++
		case r == '>':
			if depth > 0 {
				depth--
			}
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

// codeRenderer 用 chroma 渲染围栏代码块，输出内联样式（不依赖 CSS 文件）。
type codeRenderer struct {
	enabled bool
	style   *chroma.Style
}

func (c *codeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, c.renderFenced)
	reg.Register(ast.KindCodeBlock, c.renderIndented)
}

func (c *codeRenderer) renderFenced(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.FencedCodeBlock)
	lang := ""
	if n.Info != nil {
		info := string(n.Info.Segment.Value(src))
		if fields := strings.Fields(info); len(fields) > 0 {
			lang = strings.TrimSpace(fields[0])
		}
	}
	c.write(w, src, n.Lines(), lang)
	return ast.WalkContinue, nil
}

func (c *codeRenderer) renderIndented(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.CodeBlock)
	c.write(w, src, n.Lines(), "")
	return ast.WalkContinue, nil
}

func (c *codeRenderer) write(w util.BufWriter, src []byte, lines *text.Segments, lang string) {
	var code strings.Builder
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		code.Write(seg.Value(src))
	}
	raw := code.String()

	classAttr := ""
	if lang != "" {
		if !isSafeToken(lang) {
			lang = ""
		} else {
			classAttr = ` class="language-` + lang + `"`
		}
	}

	if c.enabled && lang != "" {
		lexer := lexers.Get(lang)
		if lexer == nil {
			lexer = lexers.Get(strings.ToLower(lang))
		}
		if lexer != nil {
			lexer = chroma.Coalesce(lexer)
			iterator, err := lexer.Tokenise(nil, raw)
			if err == nil {
				formatter := chromahtml.New(
					chromahtml.WithClasses(false),
					chromahtml.PreventSurroundingPre(true),
					chromahtml.WithLineNumbers(false),
				)
				var hb strings.Builder
				if err := formatter.Format(&hb, c.style, iterator); err == nil {
					_, _ = w.WriteString(`<pre class="chroma"><code` + classAttr + `>`)
					_, _ = w.WriteString(hb.String())
					_, _ = w.WriteString("</code></pre>\n")
					return
				}
			}
		}
	}
	_, _ = w.WriteString(`<pre class="chroma"><code` + classAttr + `>`)
	_, _ = w.WriteString(template.HTMLEscapeString(raw))
	_, _ = w.WriteString("</code></pre>\n")
}

// isSafeToken 校验语言名（防止属性注入）。
func isSafeToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r == '+' || r == '#' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
