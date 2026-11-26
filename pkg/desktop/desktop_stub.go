//go:build !windows || nogui

package desktop

import "errors"

// ErrUnavailable 表示当前平台无窗口外壳可用。
// macOS/Linux 上 MarkForge 运行在「浏览器模式」：控制服务器 + 默认浏览器，
// 交互体验一致。如需原生窗口，可在这些平台实现 webview_go（需要 CGO）。
var ErrUnavailable = errors.New("当前平台不支持原生窗口（将回退到浏览器模式）")

// Run 在支持的平台上打开原生窗口。
func Run(url, title string) error {
	return ErrUnavailable
}
