// Package server 提供本地开发服务器：静态托管、增量构建、文件监听与
// WebSocket 热重载。
//
// 职责边界：本包只做「预览」。生产构建与部署由 build / deploy 包负责，
// 部署前应用层会以 draft=false 重新构建，确保草稿绝不进入线上产物。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/markforge/markforge/internal/build"
	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/theme"
)

// Status 是开发服务器的运行状态（供前端展示）。
type Status struct {
	Running     bool          `json:"running"`
	URL         string        `json:"url"`
	Port        int           `json:"port"`
	Drafts      bool          `json:"drafts"`
	LastBuild   *build.Result `json:"lastBuild,omitempty"`
	LastError   string        `json:"lastError,omitempty"`
	StartedAt   time.Time     `json:"startedAt"`
	ReloadCount int           `json:"reloadCount"`
}

// Server 是本地开发服务器。
type Server struct {
	root   string
	reg    *plugin.Registry
	loader *theme.Loader
	hub    *Hub
	log    func(level, msg string)

	mu        sync.Mutex
	cfg       *config.Config
	builder   *build.Builder
	lastBuild *build.Result
	lastError string
	running   bool
	startedAt time.Time
	reloads   int
	drafts    bool

	httpSrv *http.Server
	ln      net.Listener
	port    int

	Watcher *Watcher

	// buildMu 串行化构建，避免多个文件变更同时触发重复构建。
	buildMu   sync.Mutex
	pending   bool
	building  bool
	buildCond *sync.Cond

	// buildLock 是可选的外部锁（应用层的构建锁）。手动构建、部署构建与
	// 预览重建都会写同一个输出目录，只有共用一把锁才能保证互斥。
	buildLock *sync.Mutex
}

// New 创建开发服务器（不启动）。
func New(root string, cfg *config.Config, reg *plugin.Registry, loader *theme.Loader, log func(level, msg string)) *Server {
	if log == nil {
		log = func(level, msg string) {}
	}
	s := &Server{
		root:   root,
		cfg:    cfg.Clone(),
		reg:    reg,
		loader: loader,
		hub:    NewHub(),
		log:    log,
		drafts: cfg.Server.DraftMode,
	}
	s.buildCond = sync.NewCond(&s.buildMu)
	return s
}

// Start 构建一次并开始监听。端口被占用时自动向后尝试 10 个。
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	hub := NewHub()
	s.hub = hub
	s.mu.Unlock()

	// 首次构建
	if _, err := s.buildNow(ctx); err != nil {
		return fmt.Errorf("首次构建失败: %w", err)
	}

	s.mu.Lock()
	host, port0 := s.cfg.Server.Host, s.cfg.Server.Port
	s.mu.Unlock()

	ln, port, err := listen(host, port0)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/__mf/ws", hub.serveWS)
	mux.HandleFunc("/__mf/status", s.handleStatus)
	mux.HandleFunc("/", s.handleStatic)

	// 注意：httpSrv 必须在锁内发布，Stop 会在另一 goroutine 读取它。
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	s.mu.Lock()
	s.ln = ln
	s.port = port
	s.httpSrv = srv
	s.running = true
	s.startedAt = time.Now()
	s.mu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.log("error", "HTTP 服务异常退出: "+err.Error())
		}
	}()

	// 文件监听
	w, err := NewWatcher(s.root, s.cfg, s.onFileEvent)
	if err == nil {
		s.mu.Lock()
		s.Watcher = w
		s.mu.Unlock()
		go w.Run(ctx)
	} else {
		s.log("warn", "文件监听不可用: "+err.Error())
	}

	s.log("info", fmt.Sprintf("本地预览已启动: http://%s:%d", host, port))
	return nil
}

// Stop 停止服务器与文件监听。
func (s *Server) Stop() {
	s.mu.Lock()
	wasRunning := s.running
	s.running = false
	srv := s.httpSrv
	ln := s.ln
	w := s.Watcher
	hub := s.hub
	s.httpSrv = nil
	s.ln = nil
	s.Watcher = nil
	s.mu.Unlock()
	if !wasRunning {
		return
	}
	if w != nil {
		_ = w.Close()
	}
	if hub != nil {
		hub.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if srv != nil {
		_ = srv.Shutdown(ctx)
	} else if ln != nil {
		_ = ln.Close()
	}
	s.log("info", "本地预览已停止")
}

// URL 返回预览地址。
func (s *Server) URL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", s.cfg.Server.Host, s.port)
}

// Status 返回当前状态。
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{
		Running:     s.running,
		Port:        s.port,
		Drafts:      s.drafts,
		URL:         fmt.Sprintf("http://%s:%d", s.cfg.Server.Host, s.port),
		LastBuild:   s.lastBuild,
		LastError:   s.lastError,
		StartedAt:   s.startedAt,
		ReloadCount: s.reloads,
	}
	if !s.running {
		st.URL = ""
		st.Port = 0
	}
	return st
}

// SetDrafts 切换草稿模式并重建。
func (s *Server) SetDrafts(ctx context.Context, on bool) (*build.Result, error) {
	s.mu.Lock()
	s.drafts = on
	s.cfg.Build.Drafts = on
	s.cfg.Server.DraftMode = on
	s.builder = nil // 配置变化，强制重建 builder
	running := s.running
	s.mu.Unlock()
	if !running {
		return nil, nil
	}
	return s.buildNow(ctx)
}

// UpdateConfig 应用新配置（GUI 双向同步入口）并全量重建。
func (s *Server) UpdateConfig(ctx context.Context, cfg *config.Config) (*build.Result, error) {
	s.mu.Lock()
	oldPort := s.cfg.Server.Port
	s.cfg = cfg.Clone()
	if s.drafts {
		s.cfg.Build.Drafts = true
		s.cfg.Server.DraftMode = true
	}
	if s.cfg.Server.Port != oldPort && s.running {
		// 端口变化需要重启监听
		s.mu.Unlock()
		s.Stop()
		return nil, s.Start(ctx)
	}
	s.builder = nil
	w := s.Watcher
	newCfg := s.cfg
	s.mu.Unlock()
	if w != nil {
		w.UpdateConfig(newCfg)
	}
	return s.buildNow(ctx)
}

// SetBuildLock 注入应用层构建锁，使预览重建与手动构建/部署构建互斥。
func (s *Server) SetBuildLock(mu *sync.Mutex) {
	s.mu.Lock()
	s.buildLock = mu
	s.mu.Unlock()
}

// buildNow 执行一次构建（合并短时间内的重复触发）。
func (s *Server) buildNow(ctx context.Context) (*build.Result, error) {
	s.buildMu.Lock()
	defer s.buildMu.Unlock()

	s.mu.Lock()
	lock := s.buildLock
	s.mu.Unlock()
	if lock != nil {
		lock.Lock()
		defer lock.Unlock()
	}

	s.mu.Lock()
	if s.builder == nil {
		b := build.New(s.root, s.cfg, s.reg, s.loader).
			WithLogger(s.log).
			WithProgress(s.emitProgress)
		s.builder = b
	}
	builder := s.builder
	s.mu.Unlock()

	res, err := builder.Build(ctx)
	s.mu.Lock()
	if err != nil {
		s.lastError = err.Error()
	} else {
		s.lastError = ""
		s.lastBuild = res
		s.reloads++
	}
	s.mu.Unlock()

	if err != nil {
		s.broadcast("build-error", map[string]string{"error": err.Error()})
		s.log("error", "构建失败: "+err.Error())
		return nil, err
	}
	s.broadcast("reload", map[string]any{
		"at":        time.Now().Format(time.RFC3339Nano),
		"posts":     res.Posts,
		"pages":     res.Pages,
		"ms":        res.Duration.Milliseconds(),
		"cacheHits": res.CacheHits,
	})
	return res, nil
}

func (s *Server) broadcast(event string, payload any) {
	s.mu.Lock()
	hub := s.hub
	s.mu.Unlock()
	if hub != nil {
		hub.Broadcast(event, payload)
	}
}

// emitProgress 把构建进度推送给前端（UI 的构建进度条依赖此事件）。
// 事件名与 app 层保持一致（build.progress），前端只需处理一种格式。
func (s *Server) emitProgress(p build.Progress) {
	s.broadcast("build.progress", map[string]any{
		"phase":   p.Phase,
		"done":    p.Done,
		"total":   p.Total,
		"message": p.Message,
	})
}

// onFileEvent 由 Watcher 调用（已去抖、已合并）。
func (s *Server) onFileEvent(paths []string) {
	ctx := context.Background()
	// config.yaml 变化：从磁盘重载配置（CLI 手工编辑与 GUI 编辑双向同步）
	for _, p := range paths {
		if filepath.Base(p) == config.FileName {
			newCfg, err := config.Load(s.root)
			if err != nil {
				s.log("error", "重载 config.yaml 失败: "+err.Error())
				s.broadcast("build-error", map[string]string{"error": "config.yaml: " + err.Error()})
				return
			}
			if _, err := s.UpdateConfig(ctx, newCfg); err != nil {
				s.log("error", "应用新配置失败: "+err.Error())
			} else {
				s.log("info", "配置已重载并完成重建")
			}
			return
		}
	}
	s.log("debug", "检测到变更，触发增量构建")
	if _, err := s.buildNow(ctx); err != nil {
		// 错误已广播，构建失败时保留上一次的可用产物
		return
	}
}

// handleStatic 托管 dist 产物，并向 HTML 注入热重载脚本。
//
// 热重载模式走自定义输出（需要注入脚本），关闭热重载时交给 net/http，
// 以获得 Range、目录重定向等完整语义。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	outDir := s.cfg.Abs(s.root, s.cfg.Build.OutputDir)
	live := s.cfg.Server.LiveReload
	s.mu.Unlock()

	if !live {
		target, ok := safeJoin(outDir, r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, target)
		return
	}

	target, info, data, ok := resolveAsset(outDir, r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	serveAsset(w, r, target, info, data, injectLiveReload)
}

// injectLiveReload 把热重载脚本插到 </body> 之前；没有 body 就追加到末尾。
func injectLiveReload(data []byte) []byte {
	script := liveReloadScript()
	html := string(data)
	if idx := strings.LastIndex(html, "</body>"); idx >= 0 {
		return []byte(html[:idx] + script + html[idx:])
	}
	return []byte(html + script)
}

// safeJoin 把请求 URL 映射为输出目录内的文件路径，拒绝任何越界访问。
//
// 关键点：反斜杠在 Windows 上同样是路径分隔符，必须先归一化再 Clean，
// 否则 /..%5c..%5c 之类的请求可以读出输出目录之外的文件。
func safeJoin(root, urlPath string) (string, bool) {
	p := strings.ReplaceAll(urlPath, "\\", "/")
	p = strings.TrimPrefix(path.Clean("/"+p), "/")

	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	full := filepath.Join(rootAbs, filepath.FromSlash(p))
	rel, err := filepath.Rel(rootAbs, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Status())
}

// listen 在 host:port 起监听，端口占用时向后重试。
//
// port 传 0 表示"由内核分配空闲端口"：此时必须回读真实端口，
// 否则 URL()/Status() 里会残留 0，浏览器打不开。
func listen(host string, port int) (net.Listener, int, error) {
	for i := 0; i < 10; i++ {
		p := port + i
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err != nil {
			continue
		}
		if addr, ok := ln.Addr().(*net.TCPAddr); ok {
			return ln, addr.Port, nil
		}
		return ln, p, nil
	}
	return nil, 0, fmt.Errorf("端口 %d-%d 均被占用", port, port+9)
}
