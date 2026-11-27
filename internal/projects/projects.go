// Package projects 维护「最近打开的站点」列表。
//
// 列表保存在用户目录（或 MARKFORGE_HOME）下的 recent.json，桌面端启动时据此
// 回退到上一次的站点；站点管理页用它展示历史项目，实现新建 / 打开 / 切换。
package projects

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/config"
)

// maxRecent 是列表上限，超出后丢弃最久未打开的站点。
const maxRecent = 20

// Recent 描述一个最近打开的站点。
type Recent struct {
	Root       string `json:"root"`
	Title      string `json:"title"`
	LastOpened int64  `json:"lastOpened"` // Unix 秒
}

// File 返回 recent.json 的路径：MARKFORGE_HOME 优先，否则 ~/.markforge。
func File() (string, error) {
	if home := strings.TrimSpace(os.Getenv("MARKFORGE_HOME")); home != "" {
		return filepath.Join(home, "recent.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".markforge", "recent.json"), nil
}

// Load 读取最近站点列表（按打开时间倒序）；文件不存在时返回空列表。
func Load() ([]Recent, error) {
	p, err := File()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Recent
	if err := json.Unmarshal(data, &list); err != nil {
		// 文件损坏不应阻塞启动：当作空列表处理。
		return nil, nil
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].LastOpened > list[j].LastOpened })
	return list, nil
}

// Touch 记录一次打开：把 root 放到列表最前（去重）并落盘。
func Touch(root, title string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if strings.TrimSpace(title) == "" {
		title = filepath.Base(abs)
	}
	list, _ := Load()
	out := make([]Recent, 0, len(list)+1)
	out = append(out, Recent{Root: abs, Title: title, LastOpened: time.Now().Unix()})
	for _, r := range list {
		if samePath(r.Root, abs) {
			continue
		}
		out = append(out, r)
		if len(out) >= maxRecent {
			break
		}
	}
	return save(out)
}

// Remove 从最近列表中移除指定站点。
func Remove(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	list, _ := Load()
	out := make([]Recent, 0, len(list))
	for _, r := range list {
		if !samePath(r.Root, abs) {
			out = append(out, r)
		}
	}
	return save(out)
}

// MostRecent 返回最近一个仍然有效的站点（config.yaml 存在）。
func MostRecent() (string, bool) {
	list, _ := Load()
	for _, r := range list {
		if _, err := os.Stat(filepath.Join(r.Root, config.FileName)); err == nil {
			return r.Root, true
		}
	}
	return "", false
}

// Exists 判断站点目录是否仍是有效项目。
func Exists(root string) bool {
	if root == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(root, config.FileName))
	return err == nil
}

func save(list []Recent) error {
	p, err := File()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	// 先写临时文件再原子替换，避免进程退出时留下半截 JSON。
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if a == b {
		return true
	}
	// Windows 路径大小写不敏感
	return strings.EqualFold(a, b)
}
