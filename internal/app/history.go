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

// 回收站与历史版本都把数据放在项目的 .markforge/ 下：
// 这些是运行时产物，不属于站点内容，也不会被打包进 content/。
const (
	trashDirName  = ".markforge/trash"
	historyDir    = ".markforge/history"
	historyLimit  = 30
	trashStampFmt = "20060102-150405.000000000"
)

// TrashItem 是回收站中的一条记录。
type TrashItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	DeletedAt string `json:"deletedAt"`
	Size      int    `json:"size"`
}

type trashMeta struct {
	Path      string `json:"path"`
	Title     string `json:"title"`
	DeletedAt string `json:"deletedAt"`
	Size      int    `json:"size"`
}

// HistoryEntry 是文章的一个历史快照。
type HistoryEntry struct {
	ID      string `json:"id"`
	SavedAt string `json:"savedAt"`
	Size    int    `json:"size"`
	Version string `json:"version"`
}

func (a *App) trashDir() string    { return filepath.Join(a.root, filepath.FromSlash(trashDirName)) }
func (a *App) historyRoot() string { return filepath.Join(a.root, filepath.FromSlash(historyDir)) }

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// postTitle 尽力从文章内容取标题，取不到就退化为空字符串。
func postTitle(data []byte) string {
	fm, _, err := content.SplitFrontMatter(data)
	if err != nil {
		return ""
	}
	parsed, err := content.ParseFrontMatter(fm)
	if err != nil {
		return ""
	}
	return parsed.Title
}

// ---------------------------------------------------------------------------
// 回收站
// ---------------------------------------------------------------------------

// moveToTrash 把文件移入回收站（写元信息 + 原内容，再删除原文件）。
func (a *App) moveToTrash(sourcePath, full string) error {
	data, err := os.ReadFile(full)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.trashDir(), 0o755); err != nil {
		return err
	}
	now := time.Now()
	id := now.Format(trashStampFmt) + "-" + randomHex(4)
	meta := trashMeta{
		Path:      sourcePath,
		Title:     postTitle(data),
		DeletedAt: now.Format(time.RFC3339),
		Size:      len(data),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	metaPath := filepath.Join(a.trashDir(), id+".json")
	if err := writeFileAtomic(metaPath, metaBytes); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(a.trashDir(), id+".md"), data); err != nil {
		_ = os.Remove(metaPath)
		return err
	}
	return os.Remove(full)
}

// Trash 返回回收站列表（按删除时间倒序）。
func (a *App) Trash() []TrashItem {
	out := []TrashItem{}
	entries, err := os.ReadDir(a.trashDir())
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		meta, err := readTrashMeta(a.trashDir(), id)
		if err != nil {
			continue
		}
		out = append(out, TrashItem{
			ID:        id,
			Name:      filepath.Base(meta.Path),
			Path:      meta.Path,
			Title:     meta.Title,
			DeletedAt: meta.DeletedAt,
			Size:      meta.Size,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeletedAt == out[j].DeletedAt {
			return out[i].ID > out[j].ID
		}
		return out[i].DeletedAt > out[j].DeletedAt
	})
	return out
}

// RestoreTrash 把回收站条目恢复回原路径；若原路径已被占用则自动改名。
func (a *App) RestoreTrash(id string) (string, error) {
	if err := validateTrashID(id); err != nil {
		return "", err
	}
	meta, err := readTrashMeta(a.trashDir(), id)
	if err != nil {
		return "", fmt.Errorf("回收站记录不存在: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(a.trashDir(), id+".md"))
	if err != nil {
		return "", fmt.Errorf("回收站内容缺失: %w", err)
	}
	target, err := a.safeContentPath(meta.Path)
	if err != nil {
		return "", err
	}
	rel := meta.Path
	// 原路径已存在时追加序号，绝不覆盖现有文章。
	for i := 2; ; i++ {
		if _, err := os.Stat(target); os.IsNotExist(err) {
			break
		}
		if i > 99 {
			return "", fmt.Errorf("原路径 %s 已被占用，无法恢复", meta.Path)
		}
		ext := filepath.Ext(meta.Path)
		base := strings.TrimSuffix(meta.Path, ext)
		rel = fmt.Sprintf("%s-restored-%d%s", base, i, ext)
		target, err = a.safeContentPath(rel)
		if err != nil {
			return "", err
		}
	}
	if err := writeFileAtomic(target, data); err != nil {
		return "", err
	}
	_ = os.Remove(filepath.Join(a.trashDir(), id+".md"))
	_ = os.Remove(filepath.Join(a.trashDir(), id+".json"))
	a.invalidatePosts()
	a.emit(Event{Type: "posts.changed"})
	return rel, nil
}

// DeleteTrash 从回收站彻底删除一条记录。
func (a *App) DeleteTrash(id string) error {
	if err := validateTrashID(id); err != nil {
		return err
	}
	mdErr := os.Remove(filepath.Join(a.trashDir(), id+".md"))
	jsonErr := os.Remove(filepath.Join(a.trashDir(), id+".json"))
	if mdErr != nil && jsonErr != nil {
		if os.IsNotExist(mdErr) && os.IsNotExist(jsonErr) {
			return fmt.Errorf("回收站记录不存在")
		}
		return fmt.Errorf("删除回收站记录失败")
	}
	a.emit(Event{Type: "trash.changed"})
	return nil
}

// EmptyTrash 清空回收站，返回删除的条目数。
func (a *App) EmptyTrash() (int, error) {
	entries, err := os.ReadDir(a.trashDir())
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		// 一条记录由 .json + .md 两个文件组成，按元信息文件计数。
		if strings.HasSuffix(e.Name(), ".json") {
			n++
		}
		_ = os.Remove(filepath.Join(a.trashDir(), e.Name()))
	}
	a.emit(Event{Type: "trash.changed"})
	return n, nil
}

func readTrashMeta(dir, id string) (trashMeta, error) {
	var meta trashMeta
	data, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		return meta, err
	}
	err = json.Unmarshal(data, &meta)
	return meta, err
}

// validateTrashID 约束 ID 只含时间戳与随机串，避免路径穿越。
func validateTrashID(id string) error {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("非法的回收站 ID")
	}
	return nil
}

// ---------------------------------------------------------------------------
// 历史版本
// ---------------------------------------------------------------------------

// historyKey 把文章相对路径映射为安全的目录名。
func historyKey(sourcePath string) string {
	return strings.ReplaceAll(strings.ReplaceAll(sourcePath, "/", "__"), "\\", "__")
}

// backupPostHistory 保存一份旧内容快照，并只保留最近 historyLimit 份。
func (a *App) backupPostHistory(sourcePath string, data []byte) {
	dir := filepath.Join(a.historyRoot(), historyKey(sourcePath))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	stamp := time.Now().Format(trashStampFmt)
	if err := writeFileAtomic(filepath.Join(dir, stamp+".md"), data); err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for i := 0; i < len(names)-historyLimit; i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

// PostHistory 返回文章的历史快照（最新在前）。
func (a *App) PostHistory(sourcePath string) ([]HistoryEntry, error) {
	if _, err := a.safeContentPath(sourcePath); err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	dir := filepath.Join(a.historyRoot(), historyKey(sourcePath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".md")
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, HistoryEntry{
			ID:      id,
			SavedAt: formatHistoryStamp(id),
			Size:    len(data),
			Version: contentVersion(data),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// ReadPostHistory 读取某个历史快照的完整内容。
func (a *App) ReadPostHistory(sourcePath, id string) (map[string]any, error) {
	if _, err := a.safeContentPath(sourcePath); err != nil {
		return nil, err
	}
	if err := validateHistoryID(id); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(a.historyRoot(), historyKey(sourcePath), id+".md"))
	if err != nil {
		return nil, fmt.Errorf("历史版本不存在: %w", err)
	}
	return map[string]any{
		"id":      id,
		"raw":     string(data),
		"version": contentVersion(data),
		"savedAt": formatHistoryStamp(id),
	}, nil
}

// RestorePostHistory 用历史快照覆盖当前文章（当前内容会先进入历史）。
func (a *App) RestorePostHistory(sourcePath, id string) (map[string]any, error) {
	entry, err := a.ReadPostHistory(sourcePath, id)
	if err != nil {
		return nil, err
	}
	raw, _ := entry["raw"].(string)
	version, err := a.SavePost(sourcePath, raw, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"version": version, "raw": raw}, nil
}

func validateHistoryID(id string) error {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("非法的历史版本 ID")
	}
	return nil
}

func formatHistoryStamp(id string) string {
	if t, err := time.Parse(trashStampFmt, id); err == nil {
		return t.Format("2006-01-02 15:04:05")
	}
	return id
}
