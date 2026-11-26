// Package slug 提供 URL 友好的 slug 生成能力。
//
// 与 Hexo/Hugo 的差异：这里保留 CJK 等非拉丁字符（中文标题会得到中文 URL），
// 因为现代浏览器、GitHub Pages 与 Netlify 都能正确处理 UTF-8 路径；
// 如需纯 ASCII 兼容，可在 front-matter 中显式指定 slug。
package slug

import (
	"strings"
	"unicode"
)

// Make 把任意标题转换为 URL 片段。
func Make(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		case unicode.IsSpace(r):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "untitled"
	}
	// 避免超长文件名（多数文件系统上限 255 字节）。
	if len(out) > 120 {
		out = strings.TrimRight(out[:120], "-")
	}
	return out
}
