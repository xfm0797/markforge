package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/markforge/markforge/internal/config"
)

// 最近项目记录在 ~/.markforge/recent.json，最多保留 10 条。
// 作用：无参数启动时优先回到上次的项目，而不是每次都去 ~/.markforge/site。

const maxRecent = 10

type recentProject struct {
	Root       string `json:"root"`
	Title      string `json:"title"`
	LastOpened string `json:"lastOpened"`
}

func recentFile() string {
	if h := os.Getenv("MARKFORGE_HOME"); h != "" {
		return filepath.Join(h, "recent.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".markforge", "recent.json")
}

func loadRecent() []recentProject {
	path := recentFile()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []recentProject
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	return list
}

func saveRecent(list []recentProject) {
	path := recentFile()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

// touchRecent 把项目提到最近列表最前面。
func touchRecent(root, title string) {
	list := loadRecent()
	out := []recentProject{{
		Root:       root,
		Title:      title,
		LastOpened: time.Now().Format(time.RFC3339),
	}}
	for _, p := range list {
		if p.Root == root || len(out) >= maxRecent {
			continue
		}
		out = append(out, p)
	}
	saveRecent(out)
}

// mostRecentProject 返回最近一个仍然存在的项目路径。
func mostRecentProject() string {
	for _, p := range loadRecent() {
		info, err := os.Stat(filepath.Join(p.Root, config.FileName))
		if err == nil && !info.IsDir() {
			return p.Root
		}
	}
	return ""
}

func cmdProjects(args []string) {
	list := loadRecent()
	if len(list) == 0 {
		fmt.Println("还没有最近项目。直接运行 markforge 启动后会记录。")
		return
	}
	for i, p := range list {
		mark := " "
		if info, err := os.Stat(filepath.Join(p.Root, config.FileName)); err != nil || info.IsDir() {
			mark = "!"
		}
		title := p.Title
		if title == "" {
			title = filepath.Base(p.Root)
		}
		fmt.Printf("%s %2d. %-28s %s  (%s)\n", mark, i+1, title, p.Root, p.LastOpened)
	}
}
