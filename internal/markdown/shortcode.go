package markdown

import (
	"fmt"
	"html/template"
	"regexp"
	"strings"
)

// ShortcodeFunc 是短代码的实现签名。
type ShortcodeFunc func(ctx *ShortcodeContext) (template.HTML, error)

// ShortcodeContext 提供短代码执行时所需的上下文。
type ShortcodeContext struct {
	Name          string
	Params        map[string]string
	Inner         string
	MarkdownInner bool
	// RenderMarkdown 允许短代码把内部内容按 Markdown 渲染。
	RenderMarkdown func(string) (template.HTML, error)
}

// ShortcodeRegistry 由插件系统实现（避免 markdown 反向依赖 plugin）。
type ShortcodeRegistry interface {
	LookupShortcode(name string) (ShortcodeFunc, bool)
}

type shortcodeOutput struct {
	items []template.HTML
	// renderMD 用于渲染 {{% %}} 短代码内部的 Markdown。
	renderMD func(string) (template.HTML, error)
}

// ---------------------------------------------------------------------------
// 扫描与展开
// ---------------------------------------------------------------------------

// segment 表示一段文本，isFence 为 true 时该段位于代码围栏内，不做短代码展开。
type segment struct {
	text    string
	isFence bool
}

var fenceRe = regexp.MustCompile("^\\s*(```|~~~)")

// splitFences 按行切分出「围栏内」与「围栏外」的片段。
func splitFences(src string) []segment {
	lines := strings.SplitAfter(src, "\n")
	var segs []segment
	var cur strings.Builder
	inFence := false
	var mark string
	flush := func(fence bool) {
		if cur.Len() > 0 {
			segs = append(segs, segment{text: cur.String(), isFence: fence})
			cur.Reset()
		}
	}
	for _, line := range lines {
		m := fenceRe.FindStringSubmatch(line)
		if m != nil {
			if !inFence {
				flush(false)
				inFence = true
				mark = m[1]
				cur.WriteString(line)
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(line), mark) {
				cur.WriteString(line)
				flush(true)
				inFence = false
				mark = ""
				continue
			}
		}
		cur.WriteString(line)
	}
	flush(inFence)
	return segs
}

// 占位符设计说明：
//
// 短代码与块级公式需要先占位、渲染完 Markdown 后再回填 HTML。占位符最初用
// HTML 注释，但当 renderer 关闭 raw HTML（Options.Unsafe=false）时，goldmark
// 会把注释放成 "<!-- raw HTML omitted -->"，导致回填全部失效——短代码和公式
// 会静默消失。因此这里改用纯文本占位符：文本不受 raw HTML 开关影响，
// 唯一要求是字符集不含 Markdown 强调/链接语法字符。
const (
	phBlockPrefix  = "MFPHSB" // 块级：MFPHSB<idx>X
	phInlinePrefix = "MFPHSI" // 行内：MFPHSI<idx>X
	phSuffix       = "X"
)

// expandShortcodes 把所有短代码替换为占位符，返回替换后的 Markdown 与渲染结果。
func expandShortcodes(src string, reg ShortcodeRegistry, renderMD func(string) (template.HTML, error)) (string, *shortcodeOutput, error) {
	out := &shortcodeOutput{renderMD: renderMD}
	if reg == nil || !strings.Contains(src, "{{") {
		return src, out, nil
	}
	var b strings.Builder
	for _, seg := range splitFences(src) {
		if seg.isFence {
			b.WriteString(seg.text)
			continue
		}
		expanded, err := expandSegment(seg.text, reg, out)
		if err != nil {
			return "", out, err
		}
		b.WriteString(expanded)
	}
	return b.String(), out, nil
}

func expandSegment(s string, reg ShortcodeRegistry, out *shortcodeOutput) (string, error) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		start := strings.Index(s[i:], "{{")
		if start < 0 {
			b.WriteString(s[i:])
			break
		}
		start += i
		// 形如 {{< 或 {{%
		if start+2 >= len(s) || (s[start+2] != '<' && s[start+2] != '%') {
			b.WriteString(s[i : start+2])
			i = start + 2
			continue
		}
		delim := s[start+2]
		closer := ">}}"
		if delim == '%' {
			closer = "%}}"
		}
		closeIdx := strings.Index(s[start:], closer)
		if closeIdx < 0 {
			b.WriteString(s[i:])
			break
		}
		body := strings.TrimSpace(s[start+3 : start+closeIdx])
		end := start + closeIdx + len(closer)
		b.WriteString(s[i:start])

		closing := strings.HasPrefix(body, "/")
		if closing {
			body = strings.TrimSpace(strings.TrimPrefix(body, "/"))
		}
		name, params := parseShortcodeArgs(body)
		if name == "" {
			b.WriteString(s[start:end])
			i = end
			continue
		}

		if closing {
			// 孤立闭合标签：原样输出，交由用户排查
			b.WriteString(s[start:end])
			i = end
			continue
		}

		// 判断是否为成对短代码：向后查找同名闭合标签
		closeTag := "{{" + string(delim) + " /" + name + " " + string(delim) + "}}"
		if idx := findClosing(s[end:], name, delim); idx >= 0 {
			inner := s[end : end+idx]
			fullEnd := end + idx + len(closeTag)
			// 重新计算实际闭合标签长度（允许空格差异）
			actual := closingTagLen(s[end+idx:], name, delim)
			if actual > 0 {
				fullEnd = end + idx + actual
			}
			html, err := runShortcode(reg, out, name, params, inner, delim == '%')
			if err != nil {
				return "", err
			}
			if html != "" {
				b.WriteString("\n\n" + phBlockPrefix + itoa(out.add(html)) + phSuffix + "\n\n")
			}
			i = fullEnd
			continue
		}

		html, err := runShortcode(reg, out, name, params, "", false)
		if err != nil {
			return "", err
		}
		if html == "" {
			// 未注册的短代码：保留原文，方便用户发现拼写错误
			b.WriteString(s[start:end])
		} else {
			b.WriteString(phInlinePrefix + itoa(out.add(html)) + phSuffix)
		}
		i = end
	}
	return b.String(), nil
}

func (o *shortcodeOutput) add(h template.HTML) int {
	o.items = append(o.items, h)
	return len(o.items) - 1
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func runShortcode(reg ShortcodeRegistry, out *shortcodeOutput, name string, params map[string]string, inner string, md bool) (template.HTML, error) {
	fn, ok := reg.LookupShortcode(name)
	if !ok {
		return "", nil
	}
	ctx := &ShortcodeContext{
		Name:           name,
		Params:         params,
		Inner:          inner,
		MarkdownInner:  md,
		RenderMarkdown: out.renderMD,
	}
	html, err := fn(ctx)
	if err != nil {
		return "", fmt.Errorf("短代码 %s 执行失败: %w", name, err)
	}
	return html, nil
}

// findClosing 返回同名闭合标签相对于 s 的起始下标（-1 表示不存在）。
func findClosing(s, name string, delim byte) int {
	needle := "{{" + string(delim) + " /" + name
	for off := 0; off < len(s); {
		i := strings.Index(s[off:], needle)
		if i < 0 {
			return -1
		}
		pos := off + i
		after := s[pos+len(needle):]
		// 标签名后必须是空白或直接结束
		if len(after) == 0 || after[0] == ' ' || after[0] == '\t' || after[0] == '\n' || strings.HasPrefix(after, string(delim)) {
			return pos
		}
		off = pos + len(needle)
	}
	return -1
}

// closingTagLen 计算闭合标签的真实长度。
func closingTagLen(s, name string, delim byte) int {
	if !strings.HasPrefix(s, "{{"+string(delim)) {
		return 0
	}
	closer := ">}}"
	if delim == '%' {
		closer = "%}}"
	}
	idx := strings.Index(s, closer)
	if idx < 0 {
		return 0
	}
	return idx + len(closer)
}

// parseShortcodeArgs 解析 `name key="v" flag other=1`。
func parseShortcodeArgs(body string) (string, map[string]string) {
	params := map[string]string{}
	body = strings.TrimSpace(body)
	if body == "" {
		return "", params
	}
	// 取首个 token 作为名称
	end := strings.IndexAny(body, " \t\n")
	name := body
	rest := ""
	if end >= 0 {
		name = body[:end]
		rest = body[end:]
	}
	pos := 0
	positional := 0
	for pos < len(rest) {
		for pos < len(rest) && (rest[pos] == ' ' || rest[pos] == '\t' || rest[pos] == '\n') {
			pos++
		}
		if pos >= len(rest) {
			break
		}
		// 读取 key 或裸值
		keyStart := pos
		for pos < len(rest) && rest[pos] != '=' && rest[pos] != ' ' && rest[pos] != '\t' && rest[pos] != '\n' {
			pos++
		}
		token := rest[keyStart:pos]
		if pos < len(rest) && rest[pos] == '=' {
			pos++
			val, np := readValue(rest, pos)
			params[token] = val
			pos = np
			continue
		}
		if token != "" {
			params[itoa(positional)] = token
			positional++
		}
	}
	return name, params
}

func readValue(s string, pos int) (string, int) {
	if pos >= len(s) {
		return "", pos
	}
	if s[pos] == '"' || s[pos] == '\'' {
		quote := s[pos]
		pos++
		start := pos
		for pos < len(s) && s[pos] != quote {
			pos++
		}
		val := s[start:pos]
		if pos < len(s) {
			pos++
		}
		return val, pos
	}
	start := pos
	for pos < len(s) && s[pos] != ' ' && s[pos] != '\t' && s[pos] != '\n' {
		pos++
	}
	return s[start:pos], pos
}

var (
	scBlockRe  = regexp.MustCompile(`(?:<p>)?` + phBlockPrefix + `(\d+)` + phSuffix + `(?:</p>)?`)
	scInlineRe = regexp.MustCompile(phInlinePrefix + `(\d+)` + phSuffix)
)

// restoreShortcodes 把占位符替换为短代码渲染结果。
func restoreShortcodes(html string, out *shortcodeOutput) string {
	if out == nil || len(out.items) == 0 {
		return html
	}
	get := func(s string) template.HTML {
		n := 0
		_, _ = fmt.Sscanf(s, "%d", &n)
		if n >= 0 && n < len(out.items) {
			return out.items[n]
		}
		return ""
	}
	html = scBlockRe.ReplaceAllStringFunc(html, func(m string) string {
		sub := scBlockRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		return string(get(sub[1]))
	})
	html = scInlineRe.ReplaceAllStringFunc(html, func(m string) string {
		sub := scInlineRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		return string(get(sub[1]))
	})
	return html
}
