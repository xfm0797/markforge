package license

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// refreshTimeout 是单次在线校验的超时。离线时部署不能被拖太久，
// 因此这个值刻意取得较短。
const refreshTimeout = 5 * time.Second

// Revocation 是服务端确认的吊销记录；落盘后重启仍然生效。
type Revocation struct {
	LicenseID string    `json:"licenseId"`
	Reason    string    `json:"reason"`
	RevokedAt time.Time `json:"revokedAt"`
}

type verifyResult struct {
	Licensed bool   `json:"licensed"`
	Revoked  bool   `json:"revoked"`
	Reason   string `json:"reason"`
}

// Refresh 向授权服务端确认当前授权是否仍然有效。
//
//   - 服务端确认吊销：立即回落试用，并落盘标记，重启后继续生效；
//   - 服务端确认有效：清除吊销标记；
//   - 网络不可用：保持现状（fail-open，避免断网影响正常用户），仅标记 Offline。
func (m *Manager) Refresh(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.path == "" || m.pub == nil {
		m.mu.Unlock()
		return m.Status(), nil
	}
	raw, err := os.ReadFile(m.path)
	if err != nil {
		m.mu.Unlock()
		return m.Status(), nil
	}
	token := strings.TrimSpace(string(raw))
	l, verr := Verify(m.pub, token, m.now())
	server := ""
	if l != nil {
		server = strings.TrimRight(strings.TrimSpace(l.Server), "/")
	}
	m.mu.Unlock()

	// 本地授权无效或未携带服务端地址：保持纯离线行为，不发任何请求
	if l == nil || verr != nil || server == "" {
		return m.Status(), nil
	}

	now := m.now()
	m.mu.Lock()
	checked := now
	m.checkedAt = &checked
	m.mu.Unlock()

	result, reachable := m.askServer(ctx, server, token)

	m.mu.Lock()
	m.offline = !reachable
	if reachable {
		switch {
		case result.Revoked:
			m.revoked = &Revocation{LicenseID: l.ID, Reason: result.Reason, RevokedAt: now}
			_ = writeFileAtomic(m.revocationPath(), mustJSON(m.revoked))
		case result.Licensed:
			if m.revoked != nil {
				m.revoked = nil
				_ = os.Remove(m.revocationPath())
			}
		}
	}
	m.mu.Unlock()
	return m.Status(), nil
}

func (m *Manager) askServer(ctx context.Context, server, token string) (verifyResult, bool) {
	body, err := json.Marshal(map[string]string{"key": token})
	if err != nil {
		return verifyResult{}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, server+"/api/licenses/verify", bytes.NewReader(body))
	if err != nil {
		return verifyResult{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return verifyResult{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return verifyResult{}, false
	}
	var vr verifyResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&vr); err != nil {
		return verifyResult{}, false
	}
	return vr, true
}

func (m *Manager) revocationPath() string {
	if m.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(m.path), "license.revoked.json")
}

func loadRevocation(path string) *Revocation {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var r Revocation
	if err := json.Unmarshal(data, &r); err != nil || r.LicenseID == "" {
		return nil
	}
	return &r
}

func mustJSON(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return data
}
