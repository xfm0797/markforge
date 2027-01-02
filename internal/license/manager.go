package license

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Status 是给界面使用的授权状态视图。
type Status struct {
	Licensed    bool       `json:"licensed"`
	Trial       bool       `json:"trial"`
	Edition     string     `json:"edition"` // 未授权时为 trial，否则为授权版本
	Features    []string   `json:"features"`
	IssuedTo    string     `json:"issuedTo"`
	IssuedAt    *time.Time `json:"issuedAt"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	Reason      string     `json:"reason"`
	Fingerprint string     `json:"fingerprint"`       // 本机设备指纹
	Machine     string     `json:"machine,omitempty"` // 授权绑定的设备指纹
	Revoked     bool       `json:"revoked"`           // 服务端已吊销
	Server      string     `json:"server,omitempty"`  // 授权服务端地址
	CheckedAt   *time.Time `json:"checkedAt"`         // 最近一次在线校验时间
	Offline     bool       `json:"offline"`           // 最近一次在线校验失败
}

// HasFeature 判断当前可用的授权是否包含某项功能。
func (s Status) HasFeature(name string) bool {
	if !s.Licensed {
		return false
	}
	for _, f := range s.Features {
		if f == name || f == "*" {
			return true
		}
	}
	return false
}

// Manager 管理本机授权：读取、校验、激活与停用。
type Manager struct {
	mu   sync.Mutex
	path string
	pub  *ecdsa.PublicKey
	now  func() time.Time
	http *http.Client

	// 在线吊销校验的最近结果（见 revocation.go）
	revoked   *Revocation
	checkedAt *time.Time
	offline   bool
}

// DefaultPath 返回授权码存放位置（~/.markforge/license.key）。
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".markforge", "license.key")
}

// NewManager 创建授权管理器；pub 取客户端内置公钥。
func NewManager(path string) *Manager {
	pub, _ := ParsePublicKey(DefaultPublicKeyPEM)
	m := &Manager{
		path: path,
		pub:  pub,
		now:  time.Now,
		http: &http.Client{Timeout: refreshTimeout},
	}
	// 重启后先沿用上次确认的吊销结论，等下一次在线校验再更新
	m.revoked = loadRevocation(m.revocationPath())
	return m
}

// Status 返回当前授权状态（未激活、过期或绑定其他设备时均为试用版）。
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

// Licensed 判断是否处于已授权状态。
func (m *Manager) Licensed() bool {
	return m.Status().Licensed
}

func (m *Manager) statusLocked() Status {
	st := Status{Trial: true, Edition: "trial", Features: []string{}, Fingerprint: Fingerprint()}
	if m.path == "" {
		st.Reason = "无法定位用户目录，当前为试用版"
		return st
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			st.Reason = "尚未激活授权，当前为试用版"
		} else {
			st.Reason = "读取授权文件失败，当前为试用版"
		}
		return st
	}
	if m.pub == nil {
		st.Reason = "客户端未内置验签公钥，当前为试用版"
		return st
	}
	l, verr := Verify(m.pub, string(data), m.now())
	if l == nil {
		st.Reason = "授权码无效，当前为试用版"
		return st
	}

	// 签名有效：先填授权内容，便于界面解释"为什么仍是试用版"。
	st.Edition = l.Edition
	if st.Edition == "" {
		st.Edition = "trial"
	}
	st.Features = append([]string{}, l.Features...)
	st.IssuedTo = l.IssuedTo
	issued := l.IssuedAt
	st.IssuedAt = &issued
	st.Machine = l.Machine
	if !l.ExpiresAt.IsZero() {
		exp := l.ExpiresAt
		st.ExpiresAt = &exp
	}
	st.Server = l.Server
	if m.checkedAt != nil {
		checked := *m.checkedAt
		st.CheckedAt = &checked
	}
	st.Offline = m.offline

	switch {
	case errors.Is(verr, ErrExpired):
		st.Reason = "授权已于 " + l.ExpiresAt.Format("2006-01-02") + " 过期，当前为试用版"
	case verr != nil:
		st.Reason = "授权码无效，当前为试用版"
		st.Edition, st.Features = "trial", []string{}
	case !FingerprintMatches(l.Machine):
		st.Reason = "授权已绑定其他设备（" + shortFingerprint(l.Machine) + "），当前为试用版"
	case m.revoked != nil && m.revoked.LicenseID == l.ID:
		st.Revoked = true
		st.Reason = "授权已被吊销，当前为试用版"
	default:
		st.Trial = false
		st.Licensed = true
	}
	return st
}

// Activate 校验并保存授权码。
//
// 授权若绑定了设备指纹，只允许在本机激活；不匹配时不落盘。
func (m *Manager) Activate(token string) (Status, error) {
	token = strings.TrimSpace(token)
	m.mu.Lock()
	if token == "" {
		m.mu.Unlock()
		return m.Status(), ErrInvalid
	}
	if m.pub == nil {
		m.mu.Unlock()
		return m.Status(), errors.New("客户端未内置验签公钥")
	}
	l, verr := Verify(m.pub, token, m.now())
	if l == nil {
		m.mu.Unlock()
		if verr == nil {
			verr = ErrInvalid
		}
		return m.Status(), verr
	}
	if !FingerprintMatches(l.Machine) {
		bound := l.Machine
		m.mu.Unlock()
		return m.Status(), fmt.Errorf("%w（绑定指纹 %s）", ErrWrongMachine, shortFingerprint(bound))
	}
	if m.path == "" {
		m.mu.Unlock()
		return m.Status(), errors.New("无法定位用户目录")
	}
	saveErr := writeFileAtomic(m.path, []byte(token))
	if saveErr == nil && m.revoked != nil && m.revoked.LicenseID != l.ID {
		// 换了另一份授权，清掉旧授权的吊销记录
		m.revoked = nil
		_ = os.Remove(m.revocationPath())
	}
	m.mu.Unlock()
	if saveErr != nil {
		return m.Status(), fmt.Errorf("保存授权失败: %w", saveErr)
	}
	st := m.Status()
	if verr != nil {
		// 签名有效但已过期：落盘便于展示到期时间，同时返回过期错误提示用户。
		return st, verr
	}
	return st, nil
}

// Deactivate 删除本机授权，回到试用版。
func (m *Manager) Deactivate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.path == "" {
		return nil
	}
	if err := os.Remove(m.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	// 授权文件已删除，吊销记录一并清理，避免影响后续激活其他授权
	if p := m.revocationPath(); p != "" {
		_ = os.Remove(p)
	}
	m.revoked = nil
	return nil
}

// writeFileAtomic 先写同目录临时文件再 rename，避免进程中断留下半个授权文件。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".license-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
