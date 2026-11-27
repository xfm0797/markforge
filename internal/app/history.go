package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 版本历史保存「每次覆盖前」的磁盘内容，落点 .markforge/history/<path-hash>/。
// 只保存旧版本，当前版本始终以 content/ 里的文件为准；
// 快照是尽力而为的：写历史失败绝不能阻断用户保存。

const maxHistoryPerPost = 20

func (a *App) historyDir(sourcePath string) string {
	sum := sha256.Sum256([]byte(sourcePath))
	return filepath.Join(a.root, ".markforge", "history", hex.EncodeToString(sum[:8]))
}

// snapshotBeforeSave 在写入新内容前保存旧版本。
// 与最新快照内容相同则跳过（避免无意义的重复快照）。
func (a *App) snapshotBeforeSave(sourcePath string, prev []byte) {
	ver := contentVersion(prev)
	dir := a.historyDir(sourcePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	names := listHistoryFiles(dir)
	if len(names) > 0 {
		newest := names[len(names)-1]
		if strings.HasSuffix(newest, "-"+ver+".md") {
			return
		}
	}
	name := fmt.Sprintf("%d-%s.md", time.Now().UnixNano(), ver)
	if err := os.WriteFile(filepath.Join(dir, name), prev, 0o644); err != nil {
		return
	}
	names = append(names, name)
	sort.Strings(names)
	for len(names) > maxHistoryPerPost {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

func listHistoryFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// HistoryEntry 是一个历史快照。
type HistoryEntry struct {
	ID      string `json:"id"`      // 文件名去掉 .md，恢复时使用
	SavedAt string `json:"savedAt"` // RFC3339
	Size    int64  `json:"size"`
	Version string `json:"version"`
}

// PostHistory 返回某篇文章的历史快照，按时间倒序。
func (a *App) PostHistory(sourcePath string) ([]HistoryEntry, error) {
	if _, err := a.safeContentPath(sourcePath); err != nil {
		return nil, err
	}
	dir := a.historyDir(sourcePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []HistoryEntry{}, nil
		}
		return nil, err
	}
	out := make([]HistoryEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".md")
		parts := strings.SplitN(id, "-", 2)
		if len(parts) != 2 {
			continue
		}
		ns, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, HistoryEntry{
			ID:      id,
			SavedAt: time.Unix(0, ns).Format(time.RFC3339Nano),
			Size:    info.Size(),
			Version: parts[1],
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SavedAt > out[j].SavedAt })
	return out, nil
}

func validHistoryID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	return filepath.Base(id) == id
}

func (a *App) readHistory(sourcePath, id string) ([]byte, HistoryEntry, error) {
	if !validHistoryID(id) {
		return nil, HistoryEntry{}, fmt.Errorf("无效的历史版本")
	}
	if _, err := a.safeContentPath(sourcePath); err != nil {
		return nil, HistoryEntry{}, err
	}
	parts := strings.SplitN(id, "-", 2)
	if len(parts) != 2 {
		return nil, HistoryEntry{}, fmt.Errorf("无效的历史版本")
	}
	ns, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return nil, HistoryEntry{}, fmt.Errorf("无效的历史版本")
	}
	data, err := os.ReadFile(filepath.Join(a.historyDir(sourcePath), id+".md"))
	if err != nil {
		return nil, HistoryEntry{}, fmt.Errorf("历史版本已不存在")
	}
	return data, HistoryEntry{
		ID:      id,
		SavedAt: time.Unix(0, ns).Format(time.RFC3339Nano),
		Size:    int64(len(data)),
		Version: parts[1],
	}, nil
}

// GetPostVersion 读取一个历史快照的内容。
func (a *App) GetPostVersion(sourcePath, id string) (map[string]any, error) {
	data, entry, err := a.readHistory(sourcePath, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"path":    sourcePath,
		"id":      entry.ID,
		"savedAt": entry.SavedAt,
		"raw":     string(data),
		"version": contentVersion(data),
	}, nil
}

// RestorePostVersion 把历史快照写回文章。
// 走 SavePost 的强制保存路径，因此当前内容会先被快照，
// 恢复动作本身也可再次撤销。
func (a *App) RestorePostVersion(sourcePath, id string) (string, error) {
	data, _, err := a.readHistory(sourcePath, id)
	if err != nil {
		return "", err
	}
	return a.SavePost(sourcePath, string(data), "")
}
