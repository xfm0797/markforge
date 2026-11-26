package theme

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
)

// Loader 按「项目 themes/ 目录优先，内置主题兜底」的顺序查找主题。
type Loader struct {
	// Dir 是项目的 themes 目录。
	Dir string
	// Builtin 是内嵌主题的根文件系统（内部包含 themes/<name>/...）。
	Builtin fs.FS
}

// Load 加载指定名称的主题。
func (l *Loader) Load(name string) (*Theme, error) {
	if name == "" {
		name = "paper"
	}
	if l.Dir != "" {
		dir := filepath.Join(l.Dir, name)
		if _, err := os.Stat(filepath.Join(dir, "theme.yaml")); err == nil {
			t, err := LoadDir(dir)
			if err != nil {
				return nil, err
			}
			t.Name = name
			return t, nil
		}
	}
	if l.Builtin != nil {
		sub, err := fs.Sub(l.Builtin, path.Join("themes", name))
		if err == nil {
			if _, err := fs.Stat(sub, "theme.yaml"); err == nil {
				t, err := LoadFrom(sub, true)
				if err != nil {
					return nil, err
				}
				t.Name = name
				return t, nil
			}
		}
	}
	return nil, os.ErrNotExist
}

// List 返回所有可用主题（项目目录优先覆盖内置同名主题）。
func (l *Loader) List() []*Theme {
	byName := map[string]*Theme{}
	if l.Builtin != nil {
		entries, err := fs.ReadDir(l.Builtin, "themes")
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				if t, err := l.Load(e.Name()); err == nil {
					byName[t.Name] = t
				}
			}
		}
	}
	if l.Dir != "" {
		entries, err := os.ReadDir(l.Dir)
		if err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				if t, err := LoadDir(filepath.Join(l.Dir, e.Name())); err == nil {
					t.Name = e.Name()
					byName[t.Name] = t
				}
			}
		}
	}
	out := make([]*Theme, 0, len(byName))
	for _, t := range byName {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
