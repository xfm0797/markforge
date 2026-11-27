package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PostTemplate 是新建文章时可选的正文模板。
//
// 内置模板只提供正文骨架，front-matter 由程序统一生成，这样标题里出现
// 「: 」「# 」等 YAML 敏感字符也不会破坏文章元数据。
type PostTemplate struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`

	content string
}

// postTemplateDir 是项目自定义文章模板目录。
func postTemplateDir(root string) string {
	return filepath.Join(root, ".markforge", "templates", "posts")
}

// builtinPostTemplates 返回内置正文模板。
func builtinPostTemplates() []PostTemplate {
	return []PostTemplate{
		{
			Name:        "default",
			Label:       "标准文章",
			Description: "标题 + 正文，最常用的起点。",
			Builtin:     true,
			content:     "# {{title}}\n\n",
		},
		{
			Name:        "tutorial",
			Label:       "教程",
			Description: "含目标、前置条件、步骤与小结的教程骨架。",
			Builtin:     true,
			content: `# {{title}}

## 目标

## 前置条件

## 步骤

1. 

## 小结

`,
		},
		{
			Name:        "note",
			Label:       "随笔",
			Description: "轻量记录，适合日记与想法。",
			Builtin:     true,
			content: `# {{title}}

> 记录今天的想法。

`,
		},
	}
}

// PostTemplates 返回可用模板：项目内模板优先，其次内置模板。
func (a *App) PostTemplates() []PostTemplate {
	out := []PostTemplate{}
	seen := map[string]bool{}

	dir := postTemplateDir(a.root)
	if entries, err := os.ReadDir(dir); err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			seen[stem] = true
			out = append(out, PostTemplate{
				Name:        stem,
				Label:       templateLabel(string(data), stem),
				Description: "项目模板 · .markforge/templates/posts/" + name,
				Builtin:     false,
			})
		}
	}
	for _, t := range builtinPostTemplates() {
		if seen[t.Name] {
			continue
		}
		out = append(out, t)
	}
	return out
}

// postTemplateContent 读取模板正文；项目内同名模板覆盖内置模板。
func (a *App) postTemplateContent(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "default"
	}
	// 名称只允许作为文件名，避免 ../ 之类的路径穿越。
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return "", false
	}
	if data, err := os.ReadFile(filepath.Join(postTemplateDir(a.root), name+".md")); err == nil {
		return string(data), true
	}
	for _, t := range builtinPostTemplates() {
		if t.Name == name {
			return t.content, true
		}
	}
	return "", false
}

// renderPostTemplate 替换模板占位符。
func renderPostTemplate(content, title, slug string, now time.Time) string {
	repl := strings.NewReplacer(
		"{{title}}", strings.ReplaceAll(title, "\n", " "),
		"{{slug}}", slug,
		"{{date}}", now.Format("2006-01-02 15:04:05"),
		"{{year}}", now.Format("2006"),
		"{{month}}", now.Format("01"),
		"{{day}}", now.Format("02"),
	)
	return repl.Replace(content)
}

// newPostContent 生成新文章正文；没有 front-matter 的模板会自动补一份。
func (a *App) newPostContent(title, kind, slug string, draft bool, template string, now time.Time) (string, error) {
	if kind == "page" {
		fm, err := buildPageFrontMatter(title)
		if err != nil {
			return "", err
		}
		return fm + "\n# " + strings.ReplaceAll(title, "\n", " ") + "\n\n", nil
	}
	content, ok := a.postTemplateContent(template)
	if !ok {
		return "", fmt.Errorf("文章模板 %q 不存在", template)
	}
	content = renderPostTemplate(content, title, slug, now)
	if !hasFrontMatter(content) {
		fm, err := buildNewFrontMatter(title, now, draft)
		if err != nil {
			return "", err
		}
		content = fm + "\n" + content
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content, nil
}

func hasFrontMatter(content string) bool {
	trimmed := strings.TrimLeft(content, " \t\r\n")
	return trimmed == "---" || strings.HasPrefix(trimmed, "---\n") || strings.HasPrefix(trimmed, "---\r\n")
}

// templateLabel 从正文的首个一级标题推断展示名，没有则用文件名。
func templateLabel(content, fallback string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# ") {
			label := strings.TrimSpace(strings.TrimPrefix(line, "# "))
			if label != "" && !strings.Contains(label, "{{") {
				return label
			}
			return fallback
		}
	}
	return fallback
}
