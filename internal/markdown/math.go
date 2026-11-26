package markdown

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// ---------------------------------------------------------------------------
// 数学公式
//
// 设计取舍：不在构建期运行 KaTeX（它需要 Node/JS 引擎），而是输出 KaTeX
// 约定的 \(...\) / \[...\] 定界符，由主题在浏览器里用 KaTeX auto-render 渲染。
// 这样构建产物是纯静态 HTML，CDN 或本地 KaTeX 资源都能工作。
//
// 块级公式（$$ 独占一行）在解析前被抽取为占位符，避免与 Markdown 段落规则
// 冲突；行内公式则由 goldmark 的行内解析器处理，因此 $ 出现在代码块中不会误伤。
// ---------------------------------------------------------------------------

var kindMath = ast.NewNodeKind("Math")

type mathNode struct {
	ast.BaseInline
	Value   []byte
	Display bool
}

func (n *mathNode) Kind() ast.NodeKind { return kindMath }

func (n *mathNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"value": string(n.Value)}, nil)
}

type mathExt struct{}

func (e *mathExt) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithInlineParsers(
		util.Prioritized(&mathInlineParser{}, 500),
	))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(&mathRenderer{}, 500),
	))
}

type mathInlineParser struct{}

func (p *mathInlineParser) Trigger() []byte { return []byte{'$'} }

func (p *mathInlineParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if len(line) < 3 {
		return nil
	}
	if c := block.PrecendingCharacter(); c == '\\' {
		return nil // \$ 转义
	}
	n := 0
	for n < len(line) && line[n] == '$' {
		n++
	}
	if n > 2 || n == 0 {
		return nil
	}
	start := n
	if start >= len(line) {
		return nil
	}
	// "$ 100" 这类金额不应被当作公式
	if line[start] == ' ' || line[start] == '\t' {
		return nil
	}
	delim := bytes.Repeat([]byte("$"), n)
	idx := bytes.Index(line[start:], delim)
	if idx <= 0 {
		return nil
	}
	content := line[start : start+idx]
	if len(content) == 0 || content[len(content)-1] == ' ' {
		return nil
	}
	block.Advance(start + idx + n)
	return &mathNode{Value: content, Display: n == 2}
}

type mathRenderer struct{}

func (r *mathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindMath, r.render)
}

func (r *mathRenderer) render(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*mathNode)
	if n.Display {
		_, _ = w.WriteString(`<span class="math math-display">\[`)
		_, _ = w.Write(util.EscapeHTML(n.Value))
		_, _ = w.WriteString(`\]</span>`)
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<span class="math math-inline">\(`)
	_, _ = w.Write(util.EscapeHTML(n.Value))
	_, _ = w.WriteString(`\)</span>`)
	return ast.WalkContinue, nil
}

// extractMathBlocks 把独占一行的 $$...$$ 抽取为占位注释。
func extractMathBlocks(src string) (string, []string) {
	if !strings.Contains(src, "$$") {
		return src, nil
	}
	lines := strings.Split(src, "\n")
	var out []string
	var blocks []string
	inFence := false
	fenceMark := ""
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		// 代码围栏内部不处理，避免误伤示例代码
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if !inFence {
				inFence = true
				fenceMark = trimmed[:3]
			} else if strings.HasPrefix(trimmed, fenceMark) {
				inFence = false
			}
			out = append(out, lines[i])
			continue
		}
		if !inFence && trimmed == "$$" {
			// 寻找结束的 $$
			end := -1
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == "$$" {
					end = j
					break
				}
			}
			if end > i {
				latex := strings.Join(lines[i+1:end], "\n")
				blocks = append(blocks, latex)
				// 纯文本占位符，理由见 shortcode.go 的占位符说明。
				out = append(out, "", "MFPHMB"+itoa(len(blocks)-1)+phSuffix, "")
				i = end
				continue
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n"), blocks
}

var mathPlaceholderRe = regexp.MustCompile(`(?:<p>)?MFPHMB(\d+)` + phSuffix + `(?:</p>)?`)

func restoreMathBlocks(html string, blocks []string) string {
	return mathPlaceholderRe.ReplaceAllStringFunc(html, func(m string) string {
		idx := mathPlaceholderRe.FindStringSubmatch(m)
		if len(idx) != 2 {
			return m
		}
		var n int
		_, _ = fmt.Sscanf(idx[1], "%d", &n)
		if n < 0 || n >= len(blocks) {
			return m
		}
		return `<div class="math math-display">\[` + string(util.EscapeHTML([]byte(blocks[n]))) + `\]</div>`
	})
}
