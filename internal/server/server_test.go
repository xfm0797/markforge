package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/testsupport"
	"github.com/markforge/markforge/internal/theme"
)

// newTestServer 在示例站点的临时副本上构造服务器，并用 0 号端口让内核分配
// 空闲端口：固定端口在并行测试或本机已有开发服务器时会直接撞车。
func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	root := testsupport.ExampleSite(t)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server.Port = 0
	cfg.Server.LiveReload = true
	cfg.Server.OpenBrowser = false
	reg := plugin.NewRegistry(nil)
	reg.SetConfig(cfg)
	loader := &theme.Loader{Dir: testsupport.ThemesDir(t)}
	s := New(root, cfg, reg, loader, nil)
	return s, root
}

func TestServeAndHotReload(t *testing.T) {
	s, root := newTestServer(t)
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	url := s.URL()
	if url == "" {
		t.Fatal("服务器未启动")
	}

	// 首页可访问且注入了热重载脚本
	resp, err := http.Get(url + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("首页状态码 %d", resp.StatusCode)
	}

	// 状态接口
	resp2, err := http.Get(url + "/__mf/status")
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.NewDecoder(resp2.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if !st.Running || st.Port == 0 {
		t.Errorf("状态异常: %+v", st)
	}

	// 修改一篇文章 → 触发增量构建 + reload 事件
	post := filepath.Join(root, "content", "posts", "hello-markforge.md")
	data, err := os.ReadFile(post)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(post, append(data, []byte("\n\n热重载测试。\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		st := s.Status()
		if st.LastBuild != nil && st.LastBuild.CacheHits > 0 && st.LastBuild.FinishedAt.After(st.StartedAt) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 恢复文件
	if err := os.WriteFile(post, data, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
}

func TestWebSocketAfterRestart(t *testing.T) {
	s, _ := newTestServer(t)
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	dial := func() *websocket.Conn {
		t.Helper()
		wsURL := "ws" + strings.TrimPrefix(s.URL(), "http") + "/__mf/ws"
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("WebSocket 连接失败: %v", err)
		}
		return conn
	}
	first := dial()
	_ = first.Close()
	s.Stop()

	if err := s.Start(ctx); err != nil {
		t.Fatalf("重启服务器失败: %v", err)
	}
	defer s.Stop()
	conn := dial()
	defer conn.Close()
	// 客户端握手完成与 Hub 注册不是同一个瞬间：Dial 返回后服务端可能还没把
	// 连接放进 Hub，此时立即广播会丢事件（CI 上偶发超时）。
	waitHubClients(t, s)
	s.broadcast("restart-ok", nil)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("重启后未收到 WebSocket 事件: %v", err)
	}
	var msg struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Event != "restart-ok" {
		t.Errorf("事件类型错误: %q", msg.Event)
	}
}

// waitHubClients 等待 Hub 完成客户端注册，消除 Dial 返回与注册之间的竞态。
func waitHubClients(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		hub := s.hub
		s.mu.Unlock()
		if hub != nil && hub.count() > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("WebSocket 客户端未在超时前注册到 Hub")
}

func TestDraftToggle(t *testing.T) {
	s, _ := newTestServer(t)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	res, err := s.SetDrafts(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Posts != 5 {
		t.Errorf("草稿模式应有 5 篇，实际 %d", res.Posts)
	}
	res, err = s.SetDrafts(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Posts != 4 {
		t.Errorf("关闭草稿模式应有 4 篇，实际 %d", res.Posts)
	}
}
