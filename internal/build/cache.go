package build

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/markforge/markforge/internal/content"
)

// CacheEntry 是单篇文章的渲染缓存。
type CacheEntry struct {
	Hash     string             `json:"hash"`
	HTML     string             `json:"html"`
	Summary  string             `json:"summary,omitempty"`
	Headings []*content.Heading `json:"headings,omitempty"`
}

// Cache 是持久化的增量构建缓存。
type Cache struct {
	Version     int                    `json:"version"`
	MarkdownKey string                 `json:"markdownKey"`
	PluginKey   string                 `json:"pluginKey"`
	SavedAt     time.Time              `json:"savedAt"`
	Entries     map[string]*CacheEntry `json:"entries"`
}

const cacheVersion = 3

func newCache(mdKey, pluginKey string) *Cache {
	return &Cache{
		Version:     cacheVersion,
		MarkdownKey: mdKey,
		PluginKey:   pluginKey,
		Entries:     map[string]*CacheEntry{},
		SavedAt:     time.Now(),
	}
}

// loadCache 读取缓存；文件损坏或版本不匹配时返回空缓存（下次全量构建）。
func loadCache(path string) *Cache {
	c := newCache("", "")
	data, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var loaded Cache
	if err := json.Unmarshal(data, &loaded); err != nil || loaded.Version != cacheVersion {
		return c
	}
	if loaded.Entries == nil {
		loaded.Entries = map[string]*CacheEntry{}
	}
	return &loaded
}

func saveCache(path string, c *Cache) error {
	if c == nil {
		return nil
	}
	c.SavedAt = time.Now()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
