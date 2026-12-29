package license

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Status 是给界面使用的授权状态视图。
type Status struct {
	Licensed  bool       `json:"licensed"`
	Trial     bool       `json:"trial"`
	Edition   string     `json:"edition"` // trial / pro / team
	Features  []string   `json:"features"`
	IssuedTo  string     `json:"issuedTo"`
	IssuedAt  *time.Time `json:"issuedAt"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Reason    string     `json:"reason"` // 试用时的原因说明
}

// Manager 管理本机授权：读取、校验、激活与停用。
type Manager struct {
	mu   sync.Mutex
	path string
	pub  *ecdsa.PublicKey
	now  func() time.Time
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
	return &Manager{path: path, pub: pub, now: time.Now}
}

// Status 返回当前授权状态（未激活或无效时即试用版）。
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

// Licensed 判断是否处于已授权状态。
func (m *Manager) Licensed() bool {
	return m.Status().Licensed
}

func (m *Manager) trial(reason string) Status {
	return Status{Trial: true, Edition: "trial", Features: []string{}, Reason: reason}
}

func (m *Manager) statusLocked() Status {
	if m.path == "" {
		return m.trial("无法定位用户目录，当前为试用版")
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			return m.trial("尚未激活授权，当前为试用版")
		}
		return m.trial("读取授权文件失败，当前为试用版")
	}
	if m.pub == nil {
		return m.trial("客户端未内置验签公钥，当前为试用版")
	}
	l, err := Verify(m.pub, string(data), m.now())
	if err != nil && !errors.Is(err, ErrExpired) {
		return m.trial("授权码无效，当前为试用版")
	}
	if l == nil {
		return m.trial("授权码无效，当前为试用版")
	}
	st := Status{
		Licensed:  err == nil,
		Edition:   l.Edition,
		Features:  l.Features,
		IssuedTo:  l.IssuedTo,
		IssuedAt:  &l.IssuedAt,
		ExpiresAt: nil,
	}
	if st.Features == nil {
		st.Features = []string{}
	}
	if !l.ExpiresAt.IsZero() {
		exp := l.ExpiresAt
		st.ExpiresAt = &exp
	}
	if err != nil {
		// 签名有效但已过期：保留授权内容，便于展示到期时间。
		st.Edition = "trial"
		st.Trial = true
		st.Licensed = false
		st.Reason = "授权已于 " + l.ExpiresAt.Format("2006-01-02") + " 过期，当前为试用版"
	}
	return st
}

// Activate 校验并保存授权码。
func (m *Manager) Activate(token string) (Status, error) {
	m.mu.Lock()
	if m.pub == nil {
		m.mu.Unlock()
		return m.Status(), errors.New("客户端未内置验签公钥")
	}
	l, err := Verify(m.pub, token, m.now())
	if err != nil && !errors.Is(err, ErrExpired) {
		m.mu.Unlock()
		return m.Status(), err
	}
	if l == nil {
		m.mu.Unlock()
		return m.Status(), ErrInvalid
	}
	if m.path == "" {
		m.mu.Unlock()
		return m.Status(), errors.New("无法定位用户目录")
	}
	saveErr := writeFileAtomic(m.path, []byte(strings.TrimSpace(token)))
	m.mu.Unlock()
	if saveErr != nil {
		return m.Status(), fmt.Errorf("保存授权失败: %w", saveErr)
	}
	st := m.Status()
	if err != nil {
		return st, err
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
