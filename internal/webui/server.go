// Package webui 承载桌面应用的「控制服务器」：
//
//	/                → 嵌入的 React UI
//	/api/rpc         → JSON-RPC（需要会话 token）
//	/api/events      → 事件 WebSocket（构建进度、部署日志等）
//
// 设计说明：WebView 里的页面直接加载 http://127.0.0.1:<port>/，
// 这样桌面模式与浏览器模式共享同一套 UI 与通信协议，
// 通信即为 IPC（带一次性 token 鉴权，只监听回环地址）。
package webui

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mf "github.com/markforge/markforge"
	"github.com/markforge/markforge/internal/app"
	"github.com/markforge/markforge/internal/projects"
	"github.com/markforge/markforge/internal/rpc"
	mfserver "github.com/markforge/markforge/internal/server"
)

// Control 是控制服务器。
//
// 站点切换需要替换整个 App 与 RPC 路由，因此二者都放在锁后动态读取：
// 正在处理的请求先取到当时的 handler，新请求自然落到新站点。
type Control struct {
	mu      sync.RWMutex
	app     *app.App
	handler http.Handler
	hub     *mfserver.Hub
	token   string

	srv  *http.Server
	addr string
	url  string
}

// New 创建控制服务器（不监听）。
func New(a *app.App, token string) *Control {
	c := &Control{hub: mfserver.NewHub(), token: token}
	c.install(a)
	return c
}

// install 为应用装配 RPC 并接通事件通道。
// 仅在 New 或 switchTo 持锁期间调用，无并发读者。
func (c *Control) install(a *app.App) {
	s := rpc.New(a)
	s.SetSiteManager(c)
	c.app = a
	c.handler = s.Handler()
	a.SetEmitter(c.Emit)
}

// currentApp 返回当前站点实例。
func (c *Control) currentApp() *app.App {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.app
}

// currentHandler 返回当前站点的 RPC 处理器。
func (c *Control) currentHandler() http.Handler {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.handler
}

// switchTo 把控制服务器切换到新站点，并释放旧站点资源。
func (c *Control) switchTo(next *app.App) {
	c.mu.Lock()
	old := c.app
	s := rpc.New(next)
	s.SetSiteManager(c)
	c.app = next
	c.handler = s.Handler()
	c.mu.Unlock()

	next.SetEmitter(c.Emit)
	if old != nil && old != next {
		// 先摘掉事件出口，避免旧站点的预览/构建事件串到新 UI。
		old.SetEmitter(nil)
		old.Close()
	}
}

// CloseApp 关闭当前站点（进程退出前调用）。
func (c *Control) CloseApp() {
	if a := c.currentApp(); a != nil {
		a.Close()
	}
}

// Emit 把事件广播给所有连接的前端。
func (c *Control) Emit(ev app.Event) {
	c.hub.Broadcast(ev.Type, ev.Payload)
}

// ---------------------------------------------------------------------------
// 站点管理（实现 rpc.SiteManager）
// ---------------------------------------------------------------------------

// SiteEntry 是站点在 UI 中的展示项。
type SiteEntry struct {
	Root       string `json:"root"`
	Title      string `json:"title"`
	LastOpened int64  `json:"lastOpened"`
	Exists     bool   `json:"exists"`
	Current    bool   `json:"current"`
}

// SiteList 返回当前站点与最近打开的站点列表。
func (c *Control) SiteList() (any, error) {
	cur := c.currentApp()
	if cur == nil {
		return nil, errors.New("站点尚未就绪")
	}
	recents, err := projects.Load()
	if err != nil {
		return nil, err
	}
	curEntry := c.entryFor(cur)
	entries := make([]SiteEntry, 0, len(recents)+1)
	entries = append(entries, curEntry)
	for _, r := range recents {
		if sameRoot(r.Root, curEntry.Root) {
			continue
		}
		entries = append(entries, SiteEntry{
			Root:       r.Root,
			Title:      r.Title,
			LastOpened: r.LastOpened,
			Exists:     projects.Exists(r.Root),
		})
	}
	return map[string]any{"current": curEntry, "recents": entries}, nil
}

// SwitchSite 打开指定目录已有站点并切换过去。
func (c *Control) SwitchSite(root string) (any, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("请填写站点目录")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if cur := c.currentApp(); cur != nil && sameRoot(cur.Root(), abs) {
		return c.entryFor(cur), nil
	}
	next, err := app.Open(abs, c.Emit)
	if err != nil {
		return nil, err
	}
	c.switchTo(next)
	entry := c.entryFor(next)
	_ = projects.Touch(abs, entry.Title)
	return entry, nil
}

// CreateSite 在指定目录新建站点并切换过去；失败时不切换。
func (c *Control) CreateSite(root, title, theme string) (any, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("请填写新站点目录")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Stat(abs)
	existed := statErr == nil

	next, err := app.Create(abs, c.Emit)
	if err != nil {
		return nil, err
	}
	// 创建后若配置写入失败，清理半成品，避免留下打不开的目录。
	cleanup := func() {
		next.Close()
		if !existed {
			_ = os.RemoveAll(abs)
		}
	}
	if t := strings.TrimSpace(title); t != "" {
		cfg := next.Config()
		cfg.Site.Title = t
		if err := next.SaveConfig(cfg); err != nil {
			cleanup()
			return nil, err
		}
	}
	if th := strings.TrimSpace(theme); th != "" {
		if err := next.ApplyTheme(th); err != nil {
			cleanup()
			return nil, err
		}
	}

	c.switchTo(next)
	entry := c.entryFor(next)
	_ = projects.Touch(abs, entry.Title)
	return entry, nil
}

func (c *Control) entryFor(a *app.App) SiteEntry {
	title := ""
	if a != nil {
		title = a.Config().Site.Title
	}
	if title == "" && a != nil {
		title = filepath.Base(a.Root())
	}
	e := SiteEntry{Title: title, Exists: true, Current: true}
	if a != nil {
		e.Root = a.Root()
	}
	return e
}

func sameRoot(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

// Start 监听 127.0.0.1 随机端口并开始服务。
func (c *Control) Start() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	c.addr = ln.Addr().String()
	c.url = "http://" + c.addr + "/?token=" + c.token

	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleIndex)
	mux.Handle("/api/rpc", c.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.currentHandler().ServeHTTP(w, r)
	})))
	mux.Handle("/api/theme/", c.auth(http.HandlerFunc(c.handleThemeAsset)))
	mux.HandleFunc("/api/events", c.authWS)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	c.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		_ = c.srv.Serve(ln)
	}()
	return nil
}

// URL 返回带 token 的入口地址。
func (c *Control) URL() string { return c.url }

// Addr 返回监听地址。
func (c *Control) Addr() string { return c.addr }

// Stop 停止服务。
func (c *Control) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c.hub.Close()
	if c.srv != nil {
		_ = c.srv.Shutdown(ctx)
	}
}

// authorized 校验会话 token。
//
// 用 subtle.ConstantTimeCompare 而非 ==，避免通过响应时间逐字节猜解 token；
// 虽然只监听回环地址，但同一台机器上的其他进程仍可能发起请求。
func (c *Control) authorized(r *http.Request) bool {
	if c.token == "" {
		return true
	}
	t := r.Header.Get("X-MF-Token")
	if t == "" {
		t = r.URL.Query().Get("token")
	}
	return subtle.ConstantTimeCompare([]byte(t), []byte(c.token)) == 1
}

func (c *Control) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.authorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleThemeAsset 服务当前主题的静态资源（预览 iframe 使用）。
func (c *Control) handleThemeAsset(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/theme/")
	rel = strings.TrimPrefix(rel, "asset/")
	if rel == "" || strings.Contains(rel, "..") {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	data, err := c.currentApp().ThemeAsset(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(rel, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(rel, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(rel, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (c *Control) authWS(w http.ResponseWriter, r *http.Request) {
	if !c.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	c.hub.ServeWS(w, r)
}

// handleIndex 服务嵌入的前端产物；web/dist 缺失时给出构建指引。
func (c *Control) handleIndex(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(r.URL.Path, "\\", "/")), "/")
	if rel == "" {
		rel = "index.html"
	}
	// embed.FS 本身会拒绝 ".."，这里显式拦一层，避免将来换成 os.DirFS 时留洞。
	if strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	path := rel
	if path == "" {
		path = "index.html"
	}
	data, err := mf.WebFS.ReadFile("web/dist/" + path)
	if err != nil {
		// SPA 路由回退
		if data, err = mf.WebFS.ReadFile("web/dist/index.html"); err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(fallbackHTML))
			return
		}
		path = "index.html"
	}
	switch {
	case strings.HasSuffix(path, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(path, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(path, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(path, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(path, ".png"):
		w.Header().Set("Content-Type", "image/png")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	_, _ = w.Write(data)
}

const fallbackHTML = `<!DOCTYPE html><html><head><meta charset="utf-8"><title>MarkForge</title></head>
<body style="font-family:system-ui;background:#101418;color:#e8e6e3;padding:48px">
<h1>MarkForge</h1>
<p style="color:#a8a29a">前端资源尚未构建。执行：</p>
<pre style="background:#1b2027;padding:16px;border-radius:8px">cd web &amp;&amp; pnpm install &amp;&amp; pnpm build</pre>
<p style="color:#a8a29a">然后重新编译二进制即可。</p>
</body></html>`
