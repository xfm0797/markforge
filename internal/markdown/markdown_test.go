package markdown

import (
	"html/template"
	"strings"
	"testing"
)

type fakeSC struct {
	fn map[string]ShortcodeFunc
}

func (f *fakeSC) LookupShortcode(name string) (ShortcodeFunc, bool) {
	fn, ok := f.fn[name]
	return fn, ok
}

func TestRenderGFM(t *testing.T) {
	r := New(Options{Highlight: true, HighlightStyle: "github", Unsafe: true, Math: true})
	src := "# 标题\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] 已完成\n- [ ] 待办\n\n~~删除线~~\n\n脚注[^1]\n\n[^1]: 脚注内容\n"
	res, err := r.Render(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	html := string(res.HTML)
	for _, want := range []string{"<table>", `type="checkbox"`, "<del>删除线</del>", "footnote"} {
		if !strings.Contains(html, want) {
			t.Errorf("输出缺少 %q\n%s", want, html)
		}
	}
	if len(res.Headings) != 1 || res.Headings[0].Text != "标题" {
		t.Fatalf("TOC 提取异常: %+v", res.Headings)
	}
	if res.Headings[0].ID == "" {
		t.Error("标题缺少自动 id")
	}
}

func TestRenderCodeHighlight(t *testing.T) {
	r := New(Options{Highlight: true, HighlightStyle: "monokai"})
	res, err := r.Render("```go\nfunc main() { println(\"hi\") }\n```\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	html := string(res.HTML)
	if !strings.Contains(html, `class="chroma"`) || !strings.Contains(html, "language-go") {
		t.Fatalf("代码高亮输出异常: %s", html)
	}
	if !strings.Contains(html, "span style=") {
		t.Fatalf("未产生内联样式: %s", html)
	}
}

func TestRenderMath(t *testing.T) {
	r := New(Options{Math: true})
	res, err := r.Render("行内 $a^2+b^2=c^2$ 公式。\n\n$$\n\\int_0^1 x^2 dx\n$$\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	html := string(res.HTML)
	if !strings.Contains(html, `class="math math-inline"`) {
		t.Errorf("行内公式缺失: %s", html)
	}
	if !strings.Contains(html, `class="math math-display"`) {
		t.Errorf("块级公式缺失: %s", html)
	}
	if strings.Contains(html, "MFMATHB") {
		t.Error("公式占位符未替换")
	}
}

func TestMathInsideCodeFenceUntouched(t *testing.T) {
	r := New(Options{Highlight: false, Math: true})
	res, _ := r.Render("```bash\necho $HOME $PATH\n```\n", nil)
	if strings.Contains(string(res.HTML), "math-inline") {
		t.Fatalf("代码块中的 $ 被误判为公式: %s", res.HTML)
	}
}

func TestShortcode(t *testing.T) {
	r := New(Options{})
	reg := &fakeSC{fn: map[string]ShortcodeFunc{
		"note": func(ctx *ShortcodeContext) (template.HTML, error) {
			inner, _ := ctx.RenderMarkdown(ctx.Inner)
			return template.HTML(`<div class="note">` + string(inner) + `</div>`), nil
		},
		"badge": func(ctx *ShortcodeContext) (template.HTML, error) {
			return template.HTML(`<span class="badge">` + ctx.Params["text"] + `</span>`), nil
		},
	}}
	src := "{{< note >}}\n**重点**内容\n{{< /note >}}\n\n行内徽章 {{< badge text=\"NEW\" >}} 结束。\n\n```\n{{< note >}}不展开{{< /note >}}\n```\n"
	res, err := r.Render(src, reg)
	if err != nil {
		t.Fatal(err)
	}
	html := string(res.HTML)
	if !strings.Contains(html, `<div class="note"><p><strong>重点</strong>内容</p>`) {
		t.Errorf("块级短代码渲染异常: %s", html)
	}
	if !strings.Contains(html, `<span class="badge">NEW</span>`) {
		t.Errorf("行内短代码渲染异常: %s", html)
	}
	if strings.Contains(html, "MFSB") || strings.Contains(html, "MFSI") {
		t.Errorf("占位符残留: %s", html)
	}
	if strings.Count(html, "不展开") != 1 {
		t.Error("代码块中的短代码被错误展开")
	}
}

func TestUnregisteredShortcodeKept(t *testing.T) {
	r := New(Options{})
	res, _ := r.Render("{{< unknown >}}", nil)
	if !strings.Contains(string(res.HTML), "unknown") {
		t.Errorf("未注册短代码应原样保留: %s", res.HTML)
	}
}

func TestSummaryMoreMarker(t *testing.T) {
	r := New(Options{})
	res, _ := r.Render("第一段\n\n<!--more-->\n\n第二段\n", nil)
	if !strings.Contains(string(res.Summary), "第一段") || strings.Contains(string(res.Summary), "第二段") {
		t.Fatalf("摘要切分异常: %s", res.Summary)
	}
}

func TestCJKHeadingID(t *testing.T) {
	r := New(Options{})
	res, _ := r.Render("## 中文标题\n", nil)
	if len(res.Headings) != 1 || res.Headings[0].ID == "" {
		t.Fatalf("中文标题未生成 id: %+v", res.Headings)
	}
}

// TestRenderSafeModeKeepsShortcodeAndMath 回归测试：
// 关闭 Unsafe（禁止裸 HTML）时，短代码与块级公式仍必须正常渲染。
// 历史上占位符使用 HTML 注释，Unsafe 关闭后 goldmark 会把它替换成
// "<!-- raw HTML omitted -->"，导致短代码和公式静默消失。
func TestRenderSafeModeKeepsShortcodeAndMath(t *testing.T) {
	reg := &fakeSC{fn: map[string]ShortcodeFunc{
		"badge": func(ctx *ShortcodeContext) (template.HTML, error) {
			return template.HTML(`<span class="badge">` + ctx.Params["text"] + `</span>`), nil
		},
	}}
	r := New(Options{Highlight: true, Math: true, Unsafe: false})
	src := "# 标题\n\n{{< badge text=\"安全\" >}}\n\n$$\nE = mc^2\n$$\n\n<script>alert(1)</script>\n"
	res, err := r.Render(src, reg)
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.HTML)
	if !strings.Contains(out, `class="badge"`) {
		t.Errorf("安全模式下短代码丢失: %s", out)
	}
	if !strings.Contains(out, "math-display") {
		t.Errorf("安全模式下块级公式丢失: %s", out)
	}
	if strings.Contains(out, "alert(1)") {
		t.Errorf("安全模式下裸 HTML 未被转义: %s", out)
	}
}

// TestRenderShortcodeRecursionGuard 自引用短代码不应无限递归。
// 真实风险场景：插件实现的短代码把包含自己的内容再交给 RenderMarkdown，
// 若无深度上限会直接爆栈（而不是返回可读的错误）。
func TestRenderShortcodeRecursionGuard(t *testing.T) {
	var reg ShortcodeRegistry = &fakeSC{fn: map[string]ShortcodeFunc{
		"loop": func(ctx *ShortcodeContext) (template.HTML, error) {
			return ctx.RenderMarkdown("{{< loop >}}")
		},
	}}
	r := New(Options{})
	if _, err := r.Render("{{< loop >}}", reg); err == nil {
		t.Fatal("自引用短代码应返回错误而不是无限递归")
	}
}
