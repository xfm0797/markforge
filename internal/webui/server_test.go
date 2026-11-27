package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/markforge/markforge/internal/app"
	"github.com/markforge/markforge/internal/projects"
)

// rpcCall 向控制服务器发起一次 JSON-RPC 调用。
func rpcCall(t *testing.T, base, token, method string, params any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/rpc", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-MF-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustData(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	if ok, _ := out["ok"].(bool); !ok {
		t.Fatalf("RPC 调用失败: %v", out)
	}
	data, _ := out["data"].(map[string]any)
	if data == nil {
		t.Fatalf("响应缺少 data: %v", out)
	}
	return data
}

func TestSiteCreateAndSwitch(t *testing.T) {
	t.Setenv("MARKFORGE_HOME", t.TempDir())

	base := t.TempDir()
	rootA := filepath.Join(base, "site-a")
	a, err := app.Create(rootA, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟启动流程记录当前站点
	if err := projects.Touch(rootA, "站点 A"); err != nil {
		t.Fatal(err)
	}

	c := New(a, "test-token")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	url := "http://" + c.Addr()

	// 新建站点 B：标题与主题都应落到 config.yaml
	rootB := filepath.Join(base, "site-b")
	mustData(t, rpcCall(t, url, "test-token", "projects.create", map[string]any{
		"root": rootB, "title": "站点 B", "theme": "minimal",
	}))

	info := mustData(t, rpcCall(t, url, "test-token", "app.info", map[string]any{}))
	if got := info["root"]; got != filepath.Clean(rootB) {
		t.Fatalf("切换后 app.info.root = %v，期望 %s", got, rootB)
	}
	if got := c.currentApp().Root(); got != filepath.Clean(rootB) {
		t.Fatalf("控制服务器仍指向旧站点: %s", got)
	}

	cfg := mustData(t, rpcCall(t, url, "test-token", "config.get", map[string]any{}))
	if site, ok := cfg["site"].(map[string]any); !ok || site["title"] != "站点 B" {
		t.Fatalf("站点标题未生效: %v", cfg["site"])
	}
	if theme, ok := cfg["theme"].(map[string]any); !ok || theme["name"] != "minimal" {
		t.Fatalf("主题未生效: %v", cfg["theme"])
	}

	// 列表里应有当前站点 B 与历史站点 A
	list := mustData(t, rpcCall(t, url, "test-token", "projects.list", map[string]any{}))
	cur, _ := list["current"].(map[string]any)
	if cur["root"] != filepath.Clean(rootB) {
		t.Fatalf("projects.list.current = %v", cur)
	}
	recents, _ := list["recents"].([]any)
	if len(recents) < 2 {
		t.Fatalf("最近列表应至少包含两个站点，实际 %d", len(recents))
	}

	// 模板列表通过 RPC 暴露
	if tpls, _ := rpcCall(t, url, "test-token", "projects.templates", map[string]any{})["data"].([]any); len(tpls) == 0 {
		t.Fatal("projects.templates 应返回内置站点模板")
	}
	if tpls, _ := rpcCall(t, url, "test-token", "posts.templates", map[string]any{})["data"].([]any); len(tpls) == 0 {
		t.Fatal("posts.templates 应返回内置文章模板")
	}

	// 切换回 A
	mustData(t, rpcCall(t, url, "test-token", "projects.open", map[string]any{"root": rootA}))
	if got := c.currentApp().Root(); got != filepath.Clean(rootA) {
		t.Fatalf("切换回 A 失败，当前为 %s", got)
	}

	// 打开不存在的目录应报错且不切换
	bad := rpcCall(t, url, "test-token", "projects.open", map[string]any{"root": filepath.Join(base, "not-a-site")})
	if ok, _ := bad["ok"].(bool); ok {
		t.Fatal("打开非站点目录不应成功")
	}
	if got := c.currentApp().Root(); got != filepath.Clean(rootA) {
		t.Fatalf("失败的打开操作改变了当前站点: %s", got)
	}
}
