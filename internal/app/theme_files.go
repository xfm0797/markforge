package app

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/theme"
	"github.com/markforge/markforge/internal/tpl"
)

// ThemeFile 是主题内可编辑文件的条目。
type ThemeFile struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // manifest | layout
	Size int    `json:"size"`
}

// ThemeFileContent 是主题文件的读取结果。
type ThemeFileContent struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Builtin  bool   `json:"builtin"`
	ReadOnly bool   `json:"readOnly"`
	Version  string `json:"version"`
}

// themeHistoryLimit 是每个主题保留的历史备份数量。
const themeHistoryLimit = 20

func (a *App) loadTheme(name string) (*theme.Theme, error) {
	a.mu.RLock()
	root := a.root
	builtin := a.loader.Builtin
	a.mu.RUnlock()
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("缺少主题名")
	}
	return (&theme.Loader{Dir: filepath.Join(root, "themes"), Builtin: builtin}).Load(name)
}

// ThemeFiles 列出主题内允许编辑的文件（theme.yaml 与 layouts/**/*.html）。
func (a *App) ThemeFiles(name string) ([]ThemeFile, error) {
	th, err := a.loadTheme(name)
	if err != nil {
		return nil, fmt.Errorf("主题 %q 不存在: %w", name, err)
	}
	out := make([]ThemeFile, 0, len(th.Layouts)+1)
	manifest, err := th.ReadFile("theme.yaml")
	if err != nil {
		return nil, err
	}
	out = append(out, ThemeFile{Path: "theme.yaml", Kind: "manifest", Size: len(manifest)})

	keys := make([]string, 0, len(th.Layouts))
	for k := range th.Layouts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, ThemeFile{
			Path: "layouts/" + k + ".html",
			Kind: "layout",
			Size: len(th.Layouts[k]),
		})
	}
	return out, nil
}

// ReadThemeFile 读取主题文件内容（内置主题同样可读，但只读）。
func (a *App) ReadThemeFile(name, rel string) (*ThemeFileContent, error) {
	rel, err := normalizeThemePath(rel)
	if err != nil {
		return nil, err
	}
	th, err := a.loadTheme(name)
	if err != nil {
		return nil, fmt.Errorf("主题 %q 不存在: %w", name, err)
	}
	data, err := th.ReadFile(rel)
	if err != nil {
		return nil, err
	}
	return &ThemeFileContent{
		Path:     rel,
		Content:  string(data),
		Builtin:  th.Builtin,
		ReadOnly: th.Builtin,
		Version:  contentVersion(data),
	}, nil
}

// SaveThemeFile 保存项目主题的 theme.yaml 或布局文件。
//
// 写入后立即用真实的主题加载器 + 模板引擎解析一遍：语法错误的改动会被
// 回滚，磁盘上不会留下一个「构建时才炸」的半成品主题。
func (a *App) SaveThemeFile(name, rel, content string) error {
	rel, err := normalizeThemePath(rel)
	if err != nil {
		return err
	}
	th, err := a.loadTheme(name)
	if err != nil {
		return fmt.Errorf("主题 %q 不存在: %w", name, err)
	}
	if th.Builtin {
		return fmt.Errorf("主题 %q 是内置主题（只读），请先「复制为可编辑主题」再修改", name)
	}
	dir := filepath.Clean(th.Dir)
	if dir == "" {
		return fmt.Errorf("主题 %q 没有可写的磁盘目录", name)
	}
	full := filepath.Clean(filepath.Join(dir, filepath.FromSlash(rel)))
	if !strings.HasPrefix(full, dir+string(filepath.Separator)) {
		return fmt.Errorf("路径越界：%s", rel)
	}

	old, oldErr := os.ReadFile(full)
	if oldErr == nil {
		a.backupThemeFile(name, rel, old)
	}
	if err := writeFileAtomic(full, []byte(content)); err != nil {
		return err
	}
	if err := a.validateTheme(name); err != nil {
		// 校验失败：恢复旧内容（新文件则删除），保持主题始终可用。
		if oldErr == nil {
			_ = writeFileAtomic(full, old)
		} else {
			_ = os.Remove(full)
		}
		return err
	}
	a.Logger("info", "已保存主题文件 themes/"+name+"/"+rel)
	a.emit(Event{Type: "themes.changed", Payload: map[string]string{"name": name, "path": rel}})
	return nil
}

// validateTheme 重新加载主题并解析全部模板，确保保存后的主题可以构建。
func (a *App) validateTheme(name string) error {
	th, err := a.loadTheme(name)
	if err != nil {
		return fmt.Errorf("主题元信息无效: %w", err)
	}
	if _, err := tpl.New(th, a.Config(), nil); err != nil {
		return fmt.Errorf("模板语法错误: %w", err)
	}
	return nil
}

// normalizeThemePath 只允许 theme.yaml 与 layouts/**/*.html，并拒绝路径穿越。
func normalizeThemePath(rel string) (string, error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", fmt.Errorf("缺少文件路径")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("非法路径：%s", rel)
		}
	}
	clean := path.Clean(rel)
	if clean != rel {
		return "", fmt.Errorf("非法路径：%s", rel)
	}
	if clean == "theme.yaml" {
		return clean, nil
	}
	if strings.HasPrefix(clean, "layouts/") && strings.HasSuffix(clean, ".html") && len(clean) > len("layouts/")+len(".html") {
		return clean, nil
	}
	return "", fmt.Errorf("只能编辑 theme.yaml 或 layouts/**/*.html")
}

// backupThemeFile 把旧内容写入 .markforge/theme-history/<theme>/，只保留最近若干份。
func (a *App) backupThemeFile(name, rel string, data []byte) {
	dir := filepath.Join(a.root, ".markforge", "theme-history", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	filename := strings.ReplaceAll(rel, "/", "__")
	stamp := time.Now().Format("20060102-150405.000000000")
	if err := os.WriteFile(filepath.Join(dir, stamp+"-"+filename), data, 0o644); err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= themeHistoryLimit {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // 时间戳前缀，字典序即时间序
	for i := 0; i < len(names)-themeHistoryLimit; i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

// writeFileAtomic 先写同目录临时文件再 Rename，避免保存中断留下半截文件。
func writeFileAtomic(full string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".mf-write-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, full)
}
