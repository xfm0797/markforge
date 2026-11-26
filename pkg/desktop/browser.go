package desktop

import (
	"os/exec"
	"runtime"
)

// OpenBrowser 用系统默认浏览器打开 URL（浏览器模式）。
func OpenBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("cmd", "/c", "start", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
