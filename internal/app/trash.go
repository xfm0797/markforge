package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/content"
)

// 回收站把删除变成「可撤销」操作：文件被移动到 .markforge/trash/<id>/，
// 目录内保存原始路径元数据与内容。这样误删不会直接丢内容，
// 同时不污染 content/ 目录（构建与监听都不看 .markforge）。

// trashMeta 是回收站条目的元数据（meta.json）。
type trashMeta struct {
	ID           string `json:"id"`
	OriginalPath string `json:"originalPath"` // 相对站点根，例如 content/posts/foo.md
	Title        string `json:"title"`
	DeletedAt    string `json:"deletedAt"` // RFC3339
	Size         int64  `json:"size"`
}

// TrashEntry 是回收站列表项。
type TrashEntry struct {
	ID           string `json:"id"`
	OriginalPath string `json:"originalPath"`
	Title        string `json:"title"`
	DeletedAt    string `json:"deletedAt"`
	Size         int64  `json:"size"`
}

func (a *App) trashDir() string {
	return filepath.Join(a.root, ".markforge", "trash")
}

// newTrashID 生成按时间排序、且并发下不冲突的条目 ID。
func newTrashID() string {
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	return time.Now().Format("20060102-150405.000000000") + "-" + hex.EncodeToString(rnd[:])
}

// validTrashID 拒绝路径分隔符，防止通过 id 逃逸回收站目录。
func validTrashID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	return filepath.Base(id) == id
}

// moveToTrash 把文件移入回收站。先读内容再 Rename，
// 读失败（文件不存在）会直接返回错误，不会产生空条目。
func (a *App) moveToTrash(sourcePath, full string) error {
	data, err := os.ReadFile(full)
	if err != nil {
		return err
	}
	id := newTrashID()
	dir := filepath.Join(a.trashDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	meta := trashMeta{
		ID:           id,
		OriginalPath: sourcePath,
		Title:        titleFromRaw(data, sourcePath),
		DeletedAt:    time.Now().Format(time.RFC3339Nano),
		Size:         int64(len(data)),
	}
	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), rawMeta, 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if err := os.Rename(full, filepath.Join(dir, "content.md")); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

// titleFromRaw 尽力从 front-matter 取标题，失败时退回文件名。
func titleFromRaw(data []byte, fallback string) string {
	if fm, _, err := content.SplitFrontMatter(data); err == nil && len(fm) > 0 {
		if parsed, perr := content.ParseFrontMatter(fm); perr == nil {
			if t := strings.TrimSpace(parsed.Title); t != "" {
				return t
			}
		}
	}
	base := filepath.Base(filepath.FromSlash(fallback))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// Trash 返回回收站条目，按删除时间倒序。
func (a *App) Trash() ([]TrashEntry, error) {
	entries, err := os.ReadDir(a.trashDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashEntry{}, nil
		}
		return nil, err
	}
	out := make([]TrashEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(a.trashDir(), e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var m trashMeta
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		out = append(out, TrashEntry{
			ID:           e.Name(),
			OriginalPath: m.OriginalPath,
			Title:        m.Title,
			DeletedAt:    m.DeletedAt,
			Size:         m.Size,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DeletedAt > out[j].DeletedAt })
	return out, nil
}

// RestoreTrash 从回收站恢复文章；原路径已被占用时追加 -restored-N，绝不覆盖现有内容。
func (a *App) RestoreTrash(id string) (string, error) {
	if !validTrashID(id) {
		return "", fmt.Errorf("无效的回收站条目")
	}
	dir := filepath.Join(a.trashDir(), id)
	rawMeta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return "", fmt.Errorf("回收站条目已不存在")
	}
	var meta trashMeta
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return "", fmt.Errorf("回收站条目已损坏: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "content.md"))
	if err != nil {
		return "", fmt.Errorf("回收站内容缺失: %w", err)
	}
	if _, err := a.safeContentPath(meta.OriginalPath); err != nil {
		return "", err
	}
	rel := meta.OriginalPath
	full := filepath.Join(a.root, filepath.FromSlash(rel))
	if _, err := os.Stat(full); err == nil {
		rel, full = uniqueRestorePath(a.root, rel)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return "", err
	}
	if err := os.RemoveAll(dir); err != nil {
		a.Logger("warn", "清理回收站条目失败: "+err.Error())
	}
	a.invalidatePosts()
	a.Logger("info", "已从回收站恢复 "+rel)
	a.emit(Event{Type: "posts.changed"})
	return rel, nil
}

// uniqueRestorePath 为恢复目标生成不冲突的路径。
func uniqueRestorePath(root, rel string) (string, string) {
	full := filepath.Join(root, filepath.FromSlash(rel))
	ext := filepath.Ext(full)
	base := strings.TrimSuffix(full, ext)
	baseRel := strings.TrimSuffix(rel, ext)
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-restored-%d%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return baseRel + fmt.Sprintf("-restored-%d", i) + ext, cand
		}
	}
	return rel, full
}

// PurgeTrash 彻底删除一个回收站条目。
func (a *App) PurgeTrash(id string) error {
	if !validTrashID(id) {
		return fmt.Errorf("无效的回收站条目")
	}
	return os.RemoveAll(filepath.Join(a.trashDir(), id))
}
