package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PostTemplate 是新建文章时可套用的正文模板（front-matter 由后端统一生成）。
type PostTemplate struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
	Content     string `json:"content,omitempty"`
}

var postTemplateNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// builtinPostTemplates 是随应用内置的正文模板（只读，可另存为自定义）。
func builtinPostTemplates() []PostTemplate {
	return []PostTemplate{
		{
			Name:        "blog",
			DisplayName: "博客文章",
			Description: "标题 + 正文，适合日常随笔与分享",
			Builtin:     true,
			Content:     "# {{title}}\n\n在这里开始写作。\n\n## 正文\n\n",
		},
		{
			Name:        "tutorial",
			DisplayName: "技术教程",
			Description: "背景 / 步骤 / 小结，适合长篇技术文章",
			Builtin:     true,
			Content:     "# {{title}}\n\n## 背景\n\n要解决的问题。\n\n## 步骤\n\n1. \n2. \n\n## 小结\n\n",
		},
		{
			Name:        "note",
			DisplayName: "读书笔记",
			Description: "一句话总结 + 要点 + 参考",
			Builtin:     true,
			Content:     "# {{title}}\n\n> 一句话总结\n\n## 要点\n\n- \n\n## 参考\n\n- \n",
		},
	}
}

func (a *App) postTemplateDir() string {
	return filepath.Join(a.root, ".markforge", "templates", "posts")
}

// PostTemplates 返回全部模板（内置在前、自定义按名称排序）。
func (a *App) PostTemplates() []PostTemplate {
	return a.listPostTemplates(false)
}

func (a *App) listPostTemplates(includeContent bool) []PostTemplate {
	builtins := builtinPostTemplates()
	customs := map[string]PostTemplate{}
	if entries, err := os.ReadDir(a.postTemplateDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			if !postTemplateNameRe.MatchString(name) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(a.postTemplateDir(), e.Name()))
			if err != nil {
				continue
			}
			customs[name] = PostTemplate{
				Name:        name,
				DisplayName: name,
				Description: "项目自定义模板",
				Builtin:     false,
				Content:     string(data),
			}
		}
	}

	out := make([]PostTemplate, 0, len(builtins)+len(customs))
	for _, b := range builtins {
		if c, ok := customs[b.Name]; ok {
			out = append(out, c)
			delete(customs, b.Name)
			continue
		}
		out = append(out, b)
	}
	rest := make([]PostTemplate, 0, len(customs))
	for _, c := range customs {
		rest = append(rest, c)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Name < rest[j].Name })
	out = append(out, rest...)

	if !includeContent {
		for i := range out {
			out[i].Content = ""
		}
	}
	return out
}

// GetPostTemplate 读取单个模板（含正文）。
func (a *App) GetPostTemplate(name string) (PostTemplate, error) {
	for _, t := range a.listPostTemplates(true) {
		if t.Name == name {
			return t, nil
		}
	}
	return PostTemplate{}, fmt.Errorf("模板 %q 不存在", name)
}

// SavePostTemplate 保存项目自定义模板；与内置模板同名时覆盖内置模板。
func (a *App) SavePostTemplate(name, content string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if !postTemplateNameRe.MatchString(name) {
		return fmt.Errorf("模板名 %q 不合法：只允许小写字母、数字、- 和 _（不超过 32 字符）", name)
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("模板内容不能为空")
	}
	if err := os.MkdirAll(a.postTemplateDir(), 0o755); err != nil {
		return err
	}
	full := filepath.Join(a.postTemplateDir(), name+".md")
	if err := writeFileAtomic(full, []byte(content+"\n")); err != nil {
		return err
	}
	a.Logger("info", "已保存文章模板 "+name)
	a.emit(Event{Type: "templates.changed", Payload: map[string]string{"name": name}})
	return nil
}

// DeletePostTemplate 删除项目自定义模板；内置模板（未被自定义覆盖时）不可删除。
func (a *App) DeletePostTemplate(name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if !postTemplateNameRe.MatchString(name) {
		return fmt.Errorf("模板名 %q 不合法", name)
	}
	full := filepath.Join(a.postTemplateDir(), name+".md")
	if err := os.Remove(full); err != nil {
		if os.IsNotExist(err) {
			for _, b := range builtinPostTemplates() {
				if b.Name == name {
					return fmt.Errorf("「%s」是内置模板，不能删除；可另存为自定义模板", b.DisplayName)
				}
			}
			return fmt.Errorf("模板 %q 不存在", name)
		}
		return err
	}
	a.emit(Event{Type: "templates.changed", Payload: map[string]string{"name": name}})
	return nil
}

// buildPostBody 生成新建文章的正文部分（front-matter 由调用方拼接）。
func (a *App) buildPostBody(title string, draft bool, now time.Time, templateName string) (string, error) {
	if strings.TrimSpace(templateName) == "" {
		return "# " + strings.ReplaceAll(title, "\n", " ") + "\n\n", nil
	}
	t, err := a.GetPostTemplate(strings.TrimSpace(templateName))
	if err != nil {
		return "", err
	}
	return renderPostTemplate(t.Content, title, draft, now), nil
}

// renderPostTemplate 替换模板占位符。
//
// 占位符只作用于正文：标题写入 front-matter 时仍走 YAML 序列化，
// 因此标题里的 ": "、"#"、引号不会破坏元数据。
func renderPostTemplate(src, title string, draft bool, now time.Time) string {
	r := strings.NewReplacer(
		"{{title}}", strings.ReplaceAll(title, "\n", " "),
		"{{date}}", now.Format("2006-01-02"),
		"{{datetime}}", now.Format("2006-01-02 15:04:05"),
		"{{draft}}", strconv.FormatBool(draft),
	)
	out := r.Replace(src)
	out = strings.TrimRight(out, "\n") + "\n"
	if out == "\n" {
		return "# " + strings.ReplaceAll(title, "\n", " ") + "\n\n"
	}
	return out
}
