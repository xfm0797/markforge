package app

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newTestApp(t *testing.T) (*App, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a, root
}

func pngDataURL(size int) string {
	data := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, size)...)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

// TestSavePostConflict 乐观锁：版本不匹配时必须拒绝落盘。
func TestSavePostConflict(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePost("冲突测试", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(root, rel)

	got, err := a.GetPost(rel)
	if err != nil {
		t.Fatal(err)
	}
	ver1 := got["version"].(string)
	if ver1 == "" {
		t.Fatal("GetPost 应返回 version 指纹")
	}

	// 模拟外部修改（另一个编辑器/窗口）
	if err := os.WriteFile(full, []byte("---\ntitle: 外部改动\n---\n\n别人改的\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = a.SavePost(rel, "---\ntitle: 我这边\n---\n\n我的版本\n", ver1)
	var ce *ConflictError
	if err == nil || !errors.As(err, &ce) {
		t.Fatalf("应返回 ConflictError，实际 %v", err)
	}
	if ce.Current == "" {
		t.Error("ConflictError 应携带服务器当前版本")
	}
	data, _ := os.ReadFile(full)
	if !strings.Contains(string(data), "别人改的") {
		t.Error("冲突时不应覆盖磁盘内容")
	}

	// 空版本 = 强制覆盖
	if _, err := a.SavePost(rel, "---\ntitle: 覆盖\n---\n\nok\n", ""); err != nil {
		t.Errorf("空版本应允许强制覆盖: %v", err)
	}
	// 用最新版本保存也应成功
	got2, _ := a.GetPost(rel)
	if _, err := a.SavePost(rel, got2["raw"].(string)+"\n追加\n", got2["version"].(string)); err != nil {
		t.Errorf("版本匹配时保存应成功: %v", err)
	}
}

// TestSavePostConcurrentSameVersion 两个窗口拿着同一版本同时保存：
// 必须恰好一个成功、另一个收到冲突，绝不能互相静默覆盖。
func TestSavePostConcurrentSameVersion(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePost("并发保存", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.GetPost(rel)
	if err != nil {
		t.Fatal(err)
	}
	ver := got["version"].(string)

	bodies := []string{
		"---\ntitle: 并发保存\n---\n\nA\n",
		"---\ntitle: 并发保存\n---\n\nB\n",
	}
	errs := make([]error, len(bodies))
	var wg sync.WaitGroup
	for i, body := range bodies {
		wg.Add(1)
		go func(i int, body string) {
			defer wg.Done()
			_, errs[i] = a.SavePost(rel, body, ver)
		}(i, body)
	}
	wg.Wait()

	var okCount, conflictCount int
	for _, err := range errs {
		var ce *ConflictError
		switch {
		case err == nil:
			okCount++
		case errors.As(err, &ce):
			conflictCount++
		default:
			t.Fatalf("未预期的错误: %v", err)
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("应恰好一个成功、一个冲突，实际 成功=%d 冲突=%d", okCount, conflictCount)
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != strings.TrimSpace(bodies[0]) &&
		strings.TrimSpace(string(data)) != strings.TrimSpace(bodies[1]) {
		t.Errorf("落盘内容不属于任何一次保存: %q", data)
	}
}

// TestUploadMediaNoOverwrite 同名图片必须加序号，不能覆盖旧文件。
func TestUploadMediaNoOverwrite(t *testing.T) {
	a, root := newTestApp(t)
	data := pngDataURL(32)
	u1, err := a.UploadMedia(data, "screenshot.png")
	if err != nil {
		t.Fatal(err)
	}
	u2, err := a.UploadMedia(data, "screenshot.png")
	if err != nil {
		t.Fatal(err)
	}
	if u1 == u2 {
		t.Fatalf("同名上传应产生不同 URL：%s", u1)
	}
	// 两个文件都必须真实存在且内容一致
	for _, u := range []string{u1, u2} {
		if _, err := os.Stat(filepath.Join(root, "static", strings.TrimPrefix(u, "/"))); err != nil {
			t.Errorf("上传文件缺失 %s: %v", u, err)
		}
	}
}

// TestUploadMediaSniff 声称是图片的二进制必须真的像图片。
func TestUploadMediaSniff(t *testing.T) {
	a, _ := newTestApp(t)
	evil := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("../../../etc/passwd 或 <script>alert(1)</script>"))
	if _, err := a.UploadMedia(evil, "evil.png"); err == nil {
		t.Fatal("非图片内容应被拒绝")
	}
	// 合法的 GIF、SVG、WebP 头应放行
	cases := map[string][]byte{
		"ok.gif":  []byte("GIF89a\x01\x00\x01\x00"),
		"ok.svg":  []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"),
		"ok.webp": append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), 0, 0, 0, 0),
	}
	for name, body := range cases {
		if _, err := a.UploadMedia("data:image/xxx;base64,"+base64.StdEncoding.EncodeToString(body), name); err != nil {
			t.Errorf("%s 应被接受: %v", name, err)
		}
	}
}

// TestUploadMediaSanitizeName 文件名清理：控制字符、空格、超长名。
func TestUploadMediaSanitizeName(t *testing.T) {
	a, root := newTestApp(t)
	data := pngDataURL(8)
	u, err := a.UploadMedia(data, "my screenshot\twith weird chars!.png")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(u, " ") || strings.Contains(u, "\t") || strings.Contains(u, "!") {
		t.Errorf("URL 不应包含空格/控制字符/特殊符号: %s", u)
	}
	// 超长名截断但保留扩展名
	long := strings.Repeat("长", 200) + ".png"
	u2, err := a.UploadMedia(data, long)
	if err != nil {
		t.Fatalf("超长文件名应被截断处理而非报错: %v", err)
	}
	base := filepath.Base(u2)
	if len([]rune(strings.TrimSuffix(base, ".png"))) > 120 {
		t.Errorf("文件名未截断: %d rune", len([]rune(base)))
	}
	// 位置必须在 staticDir 配置的目录下
	if _, err := os.Stat(filepath.Join(root, "static", strings.TrimPrefix(u, "/"))); err != nil {
		t.Errorf("默认应落在 static/: %v", err)
	}
}

// TestCreatePostConcurrentSameName 并发新建同名文章：两个都成功且互不覆盖。
func TestCreatePostConcurrentSameName(t *testing.T) {
	a, root := newTestApp(t)
	var mu sync.Mutex
	var paths []string
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rel, err := a.CreatePost("并发同名", "post", false)
			if err != nil {
				errCh <- err
				return
			}
			mu.Lock()
			paths = append(paths, rel)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发创建失败: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("应创建 2 篇文章，实际 %d", len(paths))
	}
	for _, p := range paths {
		data, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "并发同名") {
			t.Errorf("%s 内容被覆盖: %s", p, data)
		}
	}
}
