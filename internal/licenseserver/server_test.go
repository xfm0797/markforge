package licenseserver_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/license"
	"github.com/markforge/markforge/internal/licenseserver"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	priv, err := license.ParsePrivateKey(licenseserver.DevPrivateKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	store, err := licenseserver.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := licenseserver.New(licenseserver.Options{
		AdminToken: "secret-token",
		PrivateKey: priv,
		Store:      store,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func call(t *testing.T, ts *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, ts.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestIssueVerifyRevoke 覆盖签发 → 客户端验签 → 公开校验 → 吊销 的完整链路。
func TestIssueVerifyRevoke(t *testing.T) {
	ts := newServer(t)

	// 未带管理令牌不能签发
	if code, _ := call(t, ts, http.MethodPost, "/api/licenses", "", map[string]any{"issuedTo": "x"}); code != http.StatusUnauthorized {
		t.Fatalf("未授权签发应返回 401，实际 %d", code)
	}
	// issuedTo 必填
	if code, _ := call(t, ts, http.MethodPost, "/api/licenses", "secret-token", map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("缺少 issuedTo 应返回 400，实际 %d", code)
	}

	code, out := call(t, ts, http.MethodPost, "/api/licenses", "secret-token", map[string]any{
		"issuedTo": "team@example.com",
		"edition":  "pro",
		"days":     30,
	})
	if code != http.StatusCreated {
		t.Fatalf("签发应返回 201，实际 %d: %v", code, out)
	}
	rec, _ := out["record"].(map[string]any)
	key, _ := rec["key"].(string)
	if key == "" {
		t.Fatal("签发结果缺少授权码")
	}

	// 客户端用内置公钥应当能验签通过
	pub, err := license.ParsePublicKey(license.DefaultPublicKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	lic, err := license.Verify(pub, key, time.Now())
	if err != nil {
		t.Fatalf("客户端验签失败: %v", err)
	}
	if lic.IssuedTo != "team@example.com" || !lic.HasFeature(license.FeatureDeploy) {
		t.Errorf("授权内容不匹配: %+v", lic)
	}

	// 公开校验接口
	code, out = call(t, ts, http.MethodPost, "/api/licenses/verify", "", map[string]any{"key": key})
	if code != http.StatusOK || out["licensed"] != true {
		t.Fatalf("校验应通过: %d %v", code, out)
	}

	// 吊销后校验不通过
	licID := lic.ID
	if code, out = call(t, ts, http.MethodPost, "/api/licenses/revoke", "secret-token", map[string]any{"id": licID}); code != http.StatusOK {
		t.Fatalf("吊销失败: %d %v", code, out)
	}
	_, out = call(t, ts, http.MethodPost, "/api/licenses/verify", "", map[string]any{"key": key})
	if out["licensed"] != false || out["revoked"] != true {
		t.Errorf("吊销后仍报告有效: %v", out)
	}

	// 恢复
	if code, out = call(t, ts, http.MethodPost, "/api/licenses/revoke", "secret-token", map[string]any{"id": licID, "revoked": false}); code != http.StatusOK {
		t.Fatalf("恢复失败: %d %v", code, out)
	}
	_, out = call(t, ts, http.MethodPost, "/api/licenses/verify", "", map[string]any{"key": key})
	if out["licensed"] != true {
		t.Errorf("恢复后应重新有效: %v", out)
	}
}

func TestVerifyRejectsGarbage(t *testing.T) {
	ts := newServer(t)
	code, out := call(t, ts, http.MethodPost, "/api/licenses/verify", "", map[string]any{"key": "MF1.xxx.yyy"})
	if code != http.StatusOK {
		t.Fatalf("校验接口应返回 200，实际 %d", code)
	}
	if out["licensed"] != false {
		t.Errorf("非法授权码不应通过: %v", out)
	}
}

func TestListRequiresAdmin(t *testing.T) {
	ts := newServer(t)
	if code, _ := call(t, ts, http.MethodGet, "/api/licenses", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("列表接口未鉴权应返回 401，实际 %d", code)
	}
	if code, out := call(t, ts, http.MethodGet, "/api/licenses", "secret-token", nil); code != http.StatusOK {
		t.Fatalf("列表接口应返回 200，实际 %d %v", code, out)
	}
}
