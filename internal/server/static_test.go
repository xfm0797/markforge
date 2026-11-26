package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/theme"
)

// newStaticServer 构造一个只用于静态托管测试的服务器：不构建站点，
// 直接往输出目录里放文件，把测试焦点收敛到 HTTP 语义上。
func newStaticServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.Server.LiveReload = true
	out := filepath.Join(root, cfg.Build.OutputDir)
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	return New(root, cfg, plugin.NewRegistry(nil), &theme.Loader{Dir: t.TempDir()}, nil), out
}

func writeFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStaticConditionalGet(t *testing.T) {
	s, out := newStaticServer(t)
	page := writeFile(t, out, "index.html", "<html><body>hello</body></html>")
	// 固定成两小时前，验证 Last-Modified 取自文件而不是 time.Now()
	mod := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(page, mod, mod); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.handleStatic(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("首页状态码 %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("缺少 ETag")
	}
	if got, want := rec.Header().Get("Last-Modified"), mod.UTC().Format(http.TimeFormat); got != want {
		t.Errorf("Last-Modified = %q，期望文件 mtime %q", got, want)
	}
	if !strings.Contains(rec.Body.String(), "hello") {
		t.Error("响应体缺少页面内容")
	}
	if !strings.Contains(rec.Body.String(), "__mf/ws") {
		t.Error("热重载模式未注入客户端脚本")
	}

	// 带 If-None-Match 再取：应 304 且无 body
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	s.handleStatic(rec2, req)
	if rec2.Code != http.StatusNotModified {
		t.Errorf("ETag 命中应返回 304，实际 %d", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Errorf("304 不应带响应体，实际 %d 字节", rec2.Body.Len())
	}

	// 只带 If-Modified-Since 也应 304
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.Header.Set("If-Modified-Since", mod.UTC().Format(http.TimeFormat))
	rec3 := httptest.NewRecorder()
	s.handleStatic(rec3, req3)
	if rec3.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since 命中应返回 304，实际 %d", rec3.Code)
	}
}

func TestStaticGzip(t *testing.T) {
	s, out := newStaticServer(t)
	css := strings.Repeat(".card{color:#333;padding:1rem}\n", 100) // 约 3KB，超过压缩阈值
	writeFile(t, out, "assets/style.css", css)

	req := httptest.NewRequest(http.MethodGet, "/assets/style.css", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rec := httptest.NewRecorder()
	s.handleStatic(rec, req)

	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("应返回 gzip，实际 %q", got)
	}
	if rec.Header().Get("Vary") == "" {
		t.Error("压缩响应必须带 Vary: Accept-Encoding")
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Error("压缩后不应保留 Content-Length")
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("响应不是合法 gzip: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != css {
		t.Error("解压后内容与源文件不一致")
	}

	// 客户端不支持压缩 → 原文输出
	rec2 := httptest.NewRecorder()
	s.handleStatic(rec2, httptest.NewRequest(http.MethodGet, "/assets/style.css", nil))
	if rec2.Header().Get("Content-Encoding") != "" {
		t.Error("未声明 Accept-Encoding 时不应压缩")
	}
	if rec2.Body.String() != css {
		t.Error("未压缩时内容应原样返回")
	}

	// q=0 显式拒绝
	req3 := httptest.NewRequest(http.MethodGet, "/assets/style.css", nil)
	req3.Header.Set("Accept-Encoding", "gzip;q=0")
	rec3 := httptest.NewRecorder()
	s.handleStatic(rec3, req3)
	if rec3.Header().Get("Content-Encoding") != "" {
		t.Error("gzip;q=0 表示拒绝压缩，不应启用")
	}
}

func TestStaticSkipsCompressionForImages(t *testing.T) {
	s, out := newStaticServer(t)
	// 4KB 的伪 PNG：内容不可压缩，格式也已压缩过
	png := strings.Repeat("PNG", 1400)
	writeFile(t, out, "uploads/logo.png", png)

	req := httptest.NewRequest(http.MethodGet, "/uploads/logo.png", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	s.handleStatic(rec, req)
	if rec.Header().Get("Content-Encoding") != "" {
		t.Error("图片不应被 gzip 压缩")
	}
	if rec.Body.Len() != len(png) {
		t.Errorf("图片被改写：%d != %d", rec.Body.Len(), len(png))
	}
}

func TestStaticRangeForBinary(t *testing.T) {
	s, out := newStaticServer(t)
	data := strings.Repeat("0123456789", 100)
	writeFile(t, out, "uploads/clip.png", data)

	req := httptest.NewRequest(http.MethodGet, "/uploads/clip.png", nil)
	req.Header.Set("Range", "bytes=10-19")
	rec := httptest.NewRecorder()
	s.handleStatic(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("Range 请求应返回 206，实际 %d", rec.Code)
	}
	if got := rec.Body.String(); got != data[10:20] {
		t.Errorf("分段内容不正确: %q", got)
	}
}

func TestStaticIndexFallback(t *testing.T) {
	s, out := newStaticServer(t)
	writeFile(t, out, "about/index.html", "<html><body>about</body></html>")

	for _, p := range []string{"/about", "/about/"} {
		rec := httptest.NewRecorder()
		s.handleStatic(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s 应回退到 index.html，实际 %d", p, rec.Code)
			continue
		}
		if !strings.Contains(rec.Body.String(), "about") {
			t.Errorf("%s 返回了错误内容", p)
		}
	}

	rec := httptest.NewRecorder()
	s.handleStatic(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("不存在的路径应 404，实际 %d", rec.Code)
	}
}

func TestStaticHeadRequest(t *testing.T) {
	s, out := newStaticServer(t)
	writeFile(t, out, "index.html", "<html><body>hi</body></html>")

	rec := httptest.NewRecorder()
	s.handleStatic(rec, httptest.NewRequest(http.MethodHead, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD 应返回 200，实际 %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD 不应有响应体，实际 %d 字节", rec.Body.Len())
	}
	if rec.Header().Get("Content-Length") == "" {
		t.Error("HEAD 应给出 Content-Length")
	}
}

func TestAcceptsEncoding(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"gzip, deflate", true},
		{"br, gzip;q=0.8", true},
		{"gzip;q=0", false},
		{"deflate", false},
		{"*", true},
		{"identity", false},
	}
	for _, c := range cases {
		if got := acceptsEncoding(c.header, "gzip"); got != c.want {
			t.Errorf("acceptsEncoding(%q) = %v，期望 %v", c.header, got, c.want)
		}
	}
}
