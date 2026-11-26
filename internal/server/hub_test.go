package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestHubConcurrentBroadcast 回归测试：多 goroutine 同时广播不能 panic。
//
// gorilla/websocket 规定同一连接的所有写操作必须串行；构建事件与部署日志
// 分别来自不同 goroutine，早期实现直接并发 WriteMessage，会触发
// "concurrent write to websocket connection" panic，桌面端整体崩溃。
func TestHubConcurrentBroadcast(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	ts := httptest.NewServer(http.HandlerFunc(hub.ServeWS))
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	const writers, perWriter = 6, 40
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < perWriter; j++ {
				hub.Broadcast("reload", map[string]any{"w": id, "n": j})
			}
		}(i)
	}

	received := 0
	deadline := time.Now().Add(5 * time.Second)
	_ = conn.SetReadDeadline(deadline)
	for received < writers*perWriter {
		if _, data, err := conn.ReadMessage(); err == nil {
			var msg struct {
				Event string `json:"event"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				t.Fatalf("事件格式错误: %v", err)
			}
			received++
		} else {
			t.Fatalf("只收到 %d/%d 条事件: %v", received, writers*perWriter, err)
		}
	}
	wg.Wait()
}
