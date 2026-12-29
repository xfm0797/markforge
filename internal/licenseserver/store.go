// Package licenseserver 是授权服务端：签发、查询、吊销离线 License。
//
// 存储用单个 JSON 文件（与项目其余部分的风格一致），适合单实例部署；
// 需要多实例或多副本时把 Store 换成数据库实现即可。
package licenseserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/markforge/markforge/internal/license"
)

// Record 是服务端保存的一条授权记录。
type Record struct {
	License   license.License `json:"license"`
	Key       string          `json:"key"` // 签发的授权码原文，便于重新下发
	Revoked   bool            `json:"revoked"`
	CreatedAt time.Time       `json:"createdAt"`
	RevokedAt *time.Time      `json:"revokedAt,omitempty"`
}

// Store 是授权记录的存储；path 为空时只存在内存里（测试用）。
type Store struct {
	mu    sync.Mutex
	path  string
	items map[string]*Record
}

type storeFile struct {
	Records map[string]*Record `json:"records"`
}

// OpenStore 打开（或创建）JSON 存储文件。
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, items: map[string]*Record{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, errors.New("授权存储文件已损坏: " + err.Error())
	}
	if f.Records != nil {
		s.items = f.Records
	}
	return s, nil
}

// Save 新增或更新一条记录。
func (s *Store) Save(r *Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	s.items[r.License.ID] = r
	return s.flushLocked()
}

// Get 按授权 ID 查询。
func (s *Store) Get(id string) (*Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.items[id]
	return r, ok
}

// List 返回按签发时间倒序的记录。
func (s *Store) List() []*Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Record, 0, len(s.items))
	for _, r := range s.items {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// SetRevoked 吊销/恢复一条授权。
func (s *Store) SetRevoked(id string, revoked bool) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.items[id]
	if !ok {
		return nil, errors.New("授权不存在")
	}
	r.Revoked = revoked
	if revoked {
		now := time.Now().UTC()
		r.RevokedAt = &now
	} else {
		r.RevokedAt = nil
	}
	if err := s.flushLocked(); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) flushLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(storeFile{Records: s.items}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 唯一临时文件 + rename：并发签发时固定名字会互相截断。
	tmp, err := os.CreateTemp(dir, ".licenses-*.tmp")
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
	return os.Rename(name, s.path)
}

// newID 生成授权 ID。
func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "lic_" + hex.EncodeToString([]byte(time.Now().Format("150405.000000")))
	}
	return "lic_" + hex.EncodeToString(b)
}
