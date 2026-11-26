//go:build windows && !nogui

// Package desktop 提供桌面窗口外壳。
//
// Windows 使用 go-webview2（纯 Go 绑定 WebView2，无需 CGO），
// 因此 `go build` 默认产物即可打开原生窗口；macOS/Linux 默认使用
// 系统浏览器模式（控制服务器 + 浏览器），可通过 nogui 标签强制禁用。
package desktop

import (
	"errors"
	"runtime"

	"github.com/jchv/go-webview2"
)

// ErrUnavailable 表示当前平台无窗口外壳可用。
var ErrUnavailable = errors.New("当前平台不支持原生窗口")

// Run 在原生 WebView2 窗口中打开 UI。
func Run(url, title string) error {
	runtime.LockOSThread()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  1280,
			Height: 860,
			Center: true,
		},
	})
	if w == nil {
		return ErrUnavailable
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.Navigate(url)
	w.Run()
	return nil
}
