package server

import (
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// client 包装一条 WebSocket 连接。
//
// gorilla/websocket 明确要求同一连接的所有写操作串行化，
// 而构建事件、部署日志可能来自不同 goroutine，因此每条连接各持一把写锁。
type client struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *client) write(data []byte) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	return c.conn.WriteMessage(websocket.TextMessage, data)
}

// Hub 管理 WebSocket 客户端并广播事件。
type Hub struct {
	mu       sync.Mutex
	clients  map[*client]struct{}
	closed   bool
	upgrader websocket.Upgrader
}

// NewHub 创建事件中心。
func NewHub() *Hub {
	return &Hub{
		clients: map[*client]struct{}{},
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 4096,
			// 仅接受本地回环连接（开发服务器不暴露公网）
			CheckOrigin: func(r *http.Request) bool {
				host := r.Host
				if h, _, err := net.SplitHostPort(host); err == nil {
					host = h
				}
				return host == "127.0.0.1" || host == "localhost" || host == "::1" || host == ""
			},
		},
	}
}

// ServeWS 是 serveWS 的导出包装，供控制服务器复用。
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) { h.serveWS(w, r) }

func (h *Hub) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{conn: conn}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = conn.Close()
		return
	}
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	// 读取端：客户端只发心跳，出错即清理
	go func() {
		defer func() {
			h.mu.Lock()
			delete(h.clients, c)
			h.mu.Unlock()
			_ = conn.Close()
		}()
		conn.SetReadLimit(1024)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

// count 返回当前已注册的客户端数量，供测试等待连接就绪。
func (h *Hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Broadcast 向所有客户端推送 {"event":...,"payload":...}。
func (h *Hub) Broadcast(event string, payload any) {
	data, err := json.Marshal(map[string]any{"event": event, "payload": payload})
	if err != nil {
		return
	}
	h.mu.Lock()
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		targets = append(targets, c)
	}
	h.mu.Unlock()

	for _, c := range targets {
		c.mu.Lock()
		err := c.write(data)
		c.mu.Unlock()
		if err != nil {
			h.mu.Lock()
			delete(h.clients, c)
			h.mu.Unlock()
			_ = c.conn.Close()
		}
	}
}

// Close 断开全部客户端。
func (h *Hub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		targets = append(targets, c)
	}
	h.clients = map[*client]struct{}{}
	h.mu.Unlock()

	// 连接关闭放到锁外，避免慢连接阻塞其他 Broadcast。
	for _, c := range targets {
		_ = c.conn.Close()
	}
}

// liveReloadScript 是注入到每个 HTML 页面的热重载客户端。
// 断线自动重连：服务器重启（例如切换草稿模式）后页面自动恢复监听。
func liveReloadScript() string {
	return `<script data-mf-livereload>(function(){
  var attempts = 0, timer = null, closed = false;
  function connect() {
    if (closed) return;
    var proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
    try {
      var ws = new WebSocket(proto + location.host + '/__mf/ws');
      ws.onopen = function(){ attempts = 0; };
      ws.onmessage = function(ev) {
        try {
          var msg = JSON.parse(ev.data);
          if (msg.event === 'reload') { location.reload(); }
          else if (msg.event === 'build-error') { showBuildError(msg.payload && msg.payload.error); }
        } catch (e) {}
      };
      ws.onclose = function() {
        attempts++;
        var delay = Math.min(1000 * attempts, 5000);
        timer = setTimeout(connect, delay);
      };
    } catch (e) { timer = setTimeout(connect, 2000); }
  }
  function showBuildError(text) {
    var el = document.getElementById('__mf_build_error');
    if (!el) {
      el = document.createElement('div');
      el.id = '__mf_build_error';
      el.style.cssText = 'position:fixed;left:16px;right:16px;bottom:16px;z-index:2147483647;' +
        'background:#1f2937;color:#fecaca;border:1px solid #7f1d1d;border-radius:10px;' +
        'padding:12px 16px;font:13px/1.6 ui-monospace,monospace;white-space:pre-wrap;' +
        'box-shadow:0 12px 40px rgba(0,0,0,.4);';
      document.body.appendChild(el);
    }
    el.textContent = '构建失败：' + (text || '未知错误');
  }
  if (window.__mfObserver) { window.__mfObserver.disconnect(); }
  connect();
})();</script>`
}
