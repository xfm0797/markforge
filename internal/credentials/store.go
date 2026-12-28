// Package credentials 负责部署 Token 的安全存储。
//
// 优先使用系统凭据库（Windows Credential Manager / macOS Keychain /
// Linux Secret Service），不可用时降级为本地 AES-256-GCM 加密文件。
// Token 永不写入 config.yaml，也永不进入日志。
package credentials

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

// ErrNotFound 表示凭据不存在。
var ErrNotFound = errors.New("凭据不存在")

// Service 是凭据存储的服务命名空间。
const Service = "markforge"

// Store 是凭据存储接口。
type Store interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
	// Backend 返回后端描述（用于 UI 展示）。
	Backend() string
}

// New 返回默认存储：先尝试系统凭据库，失败自动降级到加密文件。
func New() Store {
	return &autoStore{
		keyring: &keyringStore{},
		file:    nil, // 懒加载
	}
}

// NewFile 强制使用加密文件存储（测试与无桌面环境时使用）。
func NewFile() (Store, error) {
	f, err := newFileStore()
	if err != nil {
		return nil, err
	}
	return f, nil
}

// autoStore 自动选择后端并缓存决策。
type autoStore struct {
	mu       sync.Mutex
	keyring  *keyringStore
	file     *fileStore
	decided  Store
	decidedB string
}

func (s *autoStore) pick() Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.decided != nil {
		return s.decided
	}
	// 探测系统凭据库是否可用（读写一个探测键，成功后删除）
	probe := "__probe__"
	if err := s.keyring.Set(probe, "ok"); err == nil {
		_ = s.keyring.Delete(probe)
		s.decided = s.keyring
		s.decidedB = "system-keyring"
		return s.decided
	}
	if s.file == nil {
		f, err := newFileStore()
		if err != nil {
			// 极端情况：连文件都不可写，返回一个内存存储兜底
			s.decided = &memoryStore{data: map[string]string{}}
			s.decidedB = "memory"
			return s.decided
		}
		s.file = f
	}
	s.decided = s.file
	s.decidedB = "encrypted-file"
	return s.decided
}

func (s *autoStore) Get(key string) (string, error) { return s.pick().Get(key) }
func (s *autoStore) Set(key, value string) error    { return s.pick().Set(key, value) }
func (s *autoStore) Delete(key string) error        { return s.pick().Delete(key) }
func (s *autoStore) Backend() string                { return s.decidedB }

// ---------------------------------------------------------------------------
// 系统凭据库
// ---------------------------------------------------------------------------

type keyringStore struct{}

func (k *keyringStore) Backend() string { return "system-keyring" }

// Set/Delete/Get 均以固定 service 名存储，key 是凭据键。
func (k *keyringStore) Set(key, value string) error { return keyring.Set(Service, key, value) }
func (k *keyringStore) Delete(key string) error     { return keyring.Delete(Service, key) }
func (k *keyringStore) Get(key string) (string, error) {
	return keyring.Get(Service, key)
}

// ---------------------------------------------------------------------------
// 加密文件
// ---------------------------------------------------------------------------

type fileStore struct {
	path string
	key  []byte

	// mu 串行化「读—改—写」：两个窗口同时保存 Token 时，
	// 不加锁会各自读到旧内容，后写的那次把先写的条目整个覆盖掉。
	mu sync.Mutex
}

func secretsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".markforge")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func newFileStore() (*fileStore, error) {
	dir, err := secretsDir()
	if err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dir, ".key")
	key, err := os.ReadFile(keyPath)
	if err != nil || len(key) != 32 {
		key = randomKey()
		if err := os.WriteFile(keyPath, key, 0o600); err != nil {
			return nil, err
		}
	}
	return &fileStore{path: filepath.Join(dir, "secrets.json"), key: key}, nil
}

func (f *fileStore) Backend() string { return "encrypted-file" }

// ---------------------------------------------------------------------------
// 内存（兜底）
// ---------------------------------------------------------------------------

type memoryStore struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memoryStore) Backend() string { return "memory" }
func (m *memoryStore) Get(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}
func (m *memoryStore) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string]string{}
	}
	m.data[key] = value
	return nil
}
func (m *memoryStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

// KeyName 生成平台相关的凭据键名。
func KeyName(target string) string {
	return fmt.Sprintf("deploy:%s", target)
}
