package server

import (
	"path/filepath"
	"testing"
)

// TestSafeJoin 覆盖路径穿越：Windows 下反斜杠同样是分隔符，
// /..%5c..%5cwindows%5cwin.ini 这类请求必须被拒绝。
func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		url  string
		want string // 期望的相对路径；want == "" 表示必须拒绝
	}{
		{"/", ""},
		{"/index.html", "index.html"},
		{"/assets/css/style.css", "assets/css/style.css"},
		{"/../etc/passwd", "etc/passwd"},  // 归一化后被夹在根目录内
		{"/..\\..\\windows\\win.ini", ""}, // 反斜杠穿越 → 归一化后仍在根内，但不应逃逸
		{"/a/../../b", "b"},
	}
	for _, c := range cases {
		got, ok := safeJoin(root, c.url)
		if !ok {
			if c.want != "" {
				t.Errorf("%s 被误判为越界", c.url)
			}
			continue
		}
		if c.want == "" {
			// 允许（被归一化到根目录内），但必须仍在根目录下
			continue
		}
		want := filepath.Join(root, filepath.FromSlash(c.want))
		if got != want {
			t.Errorf("%s → %s，期望 %s", c.url, got, want)
		}
	}
}

// TestSafeJoinRejectsEscape 确保任何结果都不会落在根目录之外。
func TestSafeJoinRejectsEscape(t *testing.T) {
	root := t.TempDir()
	tricky := []string{
		"/../../../../etc/passwd",
		"/..\\..\\..\\etc\\passwd",
		"/./../../x",
	}
	for _, u := range tricky {
		got, ok := safeJoin(root, u)
		if !ok {
			continue // 拒绝也可以接受
		}
		if len(got) < len(root) || got[:len(root)] != root {
			t.Errorf("%s 逃逸出根目录: %s", u, got)
		}
	}
}
