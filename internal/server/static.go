package server

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// serveAsset 输出静态文件，并处理条件请求（ETag / If-None-Match /
// If-Modified-Since）与 gzip 压缩。
//
// 为什么不用 http.ServeContent：热重载模式下 HTML 需要先注入脚本再输出，
// 而 ServeContent 会把 Reader 原样写出。这里保留等价语义（304、Content-Type、
// Content-Length）并补上压缩。
func serveAsset(w http.ResponseWriter, r *http.Request, target string, info os.FileInfo, data []byte, inject func([]byte) []byte) {
	ct := mime.TypeByExtension(filepath.Ext(target))
	if ct == "" {
		ct = http.DetectContentType(head(data, 512))
	}

	// HTML 需要注入热重载脚本；注入后大小与磁盘文件不同，但校验值仍以
	// （mtime, size）为准——文件没变，输出就不会变。
	isHTML := strings.HasSuffix(target, ".html") || strings.HasSuffix(target, ".htm") ||
		strings.Contains(ct, "text/html")
	if isHTML && inject != nil {
		data = inject(data)
		ct = "text/html; charset=utf-8"
	} else if strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "charset") {
		ct += "; charset=utf-8"
	}

	// 二进制（图片、字体、视频）与小文件没有压缩收益，交给标准库处理：
	// 这样能保留 Range 请求（预览视频时可拖动进度条）与 If-Range 语义。
	if !isHTML && !shouldGzip(r, ct, len(data)) {
		w.Header().Set("Content-Type", ct)
		http.ServeContent(w, r, filepath.Base(target), info.ModTime(), bytes.NewReader(data))
		return
	}

	gz := shouldGzip(r, ct, len(data))
	suffix := ""
	if gz {
		suffix = "-gz" // 同一 URL 的压缩/未压缩表示必须有不同的 ETag，否则缓存会串
	}
	etag := fmt.Sprintf(`W/"%x-%x%s"`, info.ModTime().UnixNano(), info.Size(), suffix)

	h := w.Header()
	h.Set("ETag", etag)
	// 关键：使用文件真实 mtime。之前传 time.Now() 会让 Last-Modified 每次请求都变，
	// 浏览器与 If-Modified-Since 永远对不上，缓存完全失效。
	h.Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
	// no-cache 表示"可以缓存，但每次都回源校验"——预览要的是改完立刻生效，
	// 而不是让用户按 Ctrl+F5。
	h.Set("Cache-Control", "no-cache")
	if gz {
		h.Add("Vary", "Accept-Encoding")
	}

	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// If-None-Match 优先于 If-Modified-Since（RFC 9110 §13.1.3）
	if r.Header.Get("If-None-Match") == "" {
		if ims := r.Header.Get("If-Modified-Since"); ims != "" {
			if t, err := http.ParseTime(ims); err == nil && !info.ModTime().Truncate(time.Second).After(t) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}

	h.Set("Content-Type", ct)
	if gz {
		h.Set("Content-Encoding", "gzip")
		// 压缩后长度未知，交给 chunked；显式删除避免残留错误长度。
		h.Del("Content-Length")
	} else {
		h.Set("Content-Length", strconv.Itoa(len(data)))
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	if gz {
		zw, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			_, _ = w.Write(data)
			return
		}
		_, _ = zw.Write(data)
		_ = zw.Close()
		return
	}
	_, _ = w.Write(data)
}

// resolveAsset 把 URL 映射到输出目录内的文件，并读入内容。
//
// 支持两种无扩展名路径：`/posts/hello` → `posts/hello/index.html`，
// `/foo/` → `foo/index.html`。
func resolveAsset(outDir, urlPath string) (string, os.FileInfo, []byte, bool) {
	base, ok := safeJoin(outDir, urlPath)
	if !ok {
		return "", nil, nil, false
	}
	try := func(p string) (string, os.FileInfo, []byte, bool) {
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			return "", nil, nil, false
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return "", nil, nil, false
		}
		return p, fi, data, true
	}
	if t, fi, d, ok := try(base); ok {
		return t, fi, d, true
	}
	return try(filepath.Join(base, "index.html"))
}

// shouldGzip 判断是否对该响应启用 gzip。
//
// 只压缩文本类：图片/字体/压缩包本身已压缩，再压一次既费 CPU 又可能变大。
// 1KB 以下压缩收益低于协议开销，直接跳过。
func shouldGzip(r *http.Request, ct string, n int) bool {
	if n < 1024 {
		return false
	}
	if !acceptsEncoding(r.Header.Get("Accept-Encoding"), "gzip") {
		return false
	}
	switch {
	case strings.HasPrefix(ct, "text/"):
		return true
	case strings.Contains(ct, "json"), strings.Contains(ct, "xml"),
		strings.Contains(ct, "javascript"), strings.Contains(ct, "svg"):
		return true
	}
	return false
}

// acceptsEncoding 解析 Accept-Encoding，支持 `gzip;q=0` 这类显式拒绝。
func acceptsEncoding(header, want string) bool {
	for _, part := range strings.Split(header, ",") {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		params := ""
		if i := strings.IndexByte(token, ';'); i >= 0 {
			token, params = strings.TrimSpace(token[:i]), token[i+1:]
		}
		if token != want && token != "*" {
			continue
		}
		if i := strings.Index(params, "q="); i >= 0 {
			v := strings.TrimSpace(strings.Split(strings.TrimSpace(params[i+2:]), ";")[0])
			if f, err := strconv.ParseFloat(v, 64); err == nil && f <= 0 {
				return false // 显式拒绝（q=0）
			}
		}
		return true
	}
	return false
}

// etagMatch 判断 If-None-Match 是否命中，支持 `*` 与逗号分隔列表。
func etagMatch(header, etag string) bool {
	if header == "" {
		return false
	}
	if strings.TrimSpace(header) == "*" {
		return true
	}
	for _, cand := range strings.Split(header, ",") {
		cand = strings.TrimSpace(cand)
		if cand == etag {
			return true
		}
		// 弱比较：W/"x" 与 "x" 视为同一表示
		if strings.TrimPrefix(cand, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

func head(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[:n]
}
