package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/theme"

	"gopkg.in/yaml.v3"
)

// SiteTemplate 是新建站点的初始化模板：主题、菜单、插件与示例内容。
//
// 模板只影响创建那一刻的初始值，之后所有内容都写进 config.yaml，
// 用户可自由修改，不会被模板反向覆盖。
type SiteTemplate struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Theme       string `json:"theme"`

	Menus   []config.MenuConfig   `json:"-"`
	Plugins []config.PluginConfig `json:"-"`
	post    *siteSamplePost
	pages   []siteSamplePage
}

type siteSamplePost struct {
	Slug  string
	Title string
	Body  string
}

type siteSamplePage struct {
	Slug  string
	Title string
	Body  string
}

// SiteTemplates 返回内置站点模板。
func SiteTemplates() []SiteTemplate {
	return []SiteTemplate{
		{
			Name:        "blog",
			Label:       "博客",
			Description: "适合个人写作：文章列表、归档、RSS 与站点地图默认开启。",
			Theme:       "paper",
			Menus: []config.MenuConfig{
				{Name: "首页", URL: "/", Weight: 1},
				{Name: "归档", URL: "/archives/", Weight: 2},
				{Name: "关于", URL: "/about/", Weight: 3},
			},
			Plugins: defaultPlugins(),
			post: &siteSamplePost{
				Slug:  "hello-markforge",
				Title: "欢迎使用 MarkForge",
				Body: `# 欢迎使用 MarkForge

1. 在左侧新建文章，直接写 Markdown
2. 打开右侧预览，保存即热重载
3. 在「部署」页绑定平台，一键发布

> 这篇文章可以随意修改或删除。
`,
			},
			pages: []siteSamplePage{aboutPage("用一句话介绍你自己。")},
		},
		{
			Name:        "docs",
			Label:       "文档站",
			Description: "适合产品手册与知识库：精简主题、目录插件，关闭 RSS 与站点地图。",
			Theme:       "minimal",
			Menus: []config.MenuConfig{
				{Name: "首页", URL: "/", Weight: 1},
				{Name: "指南", URL: "/posts/quickstart/", Weight: 2},
				{Name: "关于", URL: "/about/", Weight: 3},
			},
			Plugins: []config.PluginConfig{
				{Name: "toc", Options: map[string]any{"minLevel": 2, "maxLevel": 4}},
				{Name: "reading-time"},
				{Name: "external-links"},
				{Name: "rss", Enabled: config.Bool(false)},
				{Name: "sitemap", Enabled: config.Bool(false)},
			},
			post: &siteSamplePost{
				Slug:  "quickstart",
				Title: "快速开始",
				Body: `# 快速开始

## 安装

下载对应平台的可执行文件，或从源码构建。

## 写第一篇文档

在「文章」页新建内容，使用 Markdown 撰写，右侧实时预览。

## 发布

在「部署」页选择平台，完成授权后一键发布。
`,
			},
			pages: []siteSamplePage{aboutPage("介绍这个文档站解决的问题与适用人群。")},
		},
		{
			Name:        "portfolio",
			Label:       "作品集",
			Description: "适合展示个人项目：精简主题、作品页面，关闭 RSS 与站点地图。",
			Theme:       "minimal",
			Menus: []config.MenuConfig{
				{Name: "首页", URL: "/", Weight: 1},
				{Name: "作品", URL: "/works/", Weight: 2},
				{Name: "关于", URL: "/about/", Weight: 3},
			},
			Plugins: []config.PluginConfig{
				{Name: "external-links"},
				{Name: "reading-time"},
				{Name: "rss", Enabled: config.Bool(false)},
				{Name: "sitemap", Enabled: config.Bool(false)},
			},
			pages: []siteSamplePage{
				{Slug: "works", Title: "作品", Body: "# 作品\n\n在这里列出你的项目：名称、一句话简介、链接。\n"},
				aboutPage("介绍你的经历与擅长的方向。"),
			},
		},
	}
}

// SiteTemplateFor 按名称查找模板；name 为空时返回默认的博客模板。
func SiteTemplateFor(name string) (SiteTemplate, bool) {
	name = strings.TrimSpace(name)
	all := SiteTemplates()
	if name == "" {
		return all[0], true
	}
	for _, t := range all {
		if t.Name == name {
			return t, true
		}
	}
	return SiteTemplate{}, false
}

// siteConfig 依据模板与用户选项生成初始配置。
func siteConfig(tpl SiteTemplate, opts SiteOptions) (*config.Config, error) {
	cfg := config.Default()
	cfg.Site.BaseURL = "http://localhost:4000"
	if strings.TrimSpace(opts.Title) != "" {
		cfg.Site.Title = strings.TrimSpace(opts.Title)
	}
	if len(tpl.Menus) > 0 {
		cfg.Menus = append([]config.MenuConfig(nil), tpl.Menus...)
	}
	if len(tpl.Plugins) > 0 {
		cfg.Plugins = clonePlugins(tpl.Plugins)
	}
	themeName := strings.TrimSpace(opts.Theme)
	if themeName == "" {
		themeName = tpl.Theme
	}
	if themeName != "" {
		th, err := (&theme.Loader{Dir: "", Builtin: BuiltinThemes}).Load(themeName)
		if err != nil {
			return nil, fmt.Errorf("主题 %q 不存在: %w", themeName, err)
		}
		cfg.Theme.Name = themeName
		cfg.Theme.Params = th.Defaults()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// writeSiteSamples 写入模板自带的示例文章与页面。
func writeSiteSamples(root string, tpl SiteTemplate) error {
	now := time.Now()
	if tpl.post != nil {
		fm, err := buildNewFrontMatter(tpl.post.Title, now, false)
		if err != nil {
			return err
		}
		path := filepath.Join(root, "content", "posts", tpl.post.Slug+".md")
		if err := os.WriteFile(path, []byte(fm+"\n"+tpl.post.Body), 0o644); err != nil {
			return err
		}
	}
	for _, p := range tpl.pages {
		fm, err := buildPageFrontMatter(p.Title)
		if err != nil {
			return err
		}
		path := filepath.Join(root, "content", "pages", p.Slug+".md")
		if err := os.WriteFile(path, []byte(fm+"\n"+p.Body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func buildPageFrontMatter(title string) (string, error) {
	type pageFM struct {
		Title  string `yaml:"title"`
		Layout string `yaml:"layout"`
	}
	data, err := yaml.Marshal(pageFM{Title: title, Layout: "page"})
	if err != nil {
		return "", err
	}
	return "---\n" + string(data) + "---\n", nil
}

func aboutPage(intro string) siteSamplePage {
	return siteSamplePage{
		Slug:  "about",
		Title: "关于",
		Body:  "# 关于\n\n" + intro + "\n",
	}
}

func defaultPlugins() []config.PluginConfig {
	return clonePlugins(config.Default().Plugins)
}

func clonePlugins(in []config.PluginConfig) []config.PluginConfig {
	out := make([]config.PluginConfig, len(in))
	for i, p := range in {
		out[i] = p
		if p.Options != nil {
			opts := make(map[string]any, len(p.Options))
			for k, v := range p.Options {
				opts[k] = v
			}
			out[i].Options = opts
		}
		if p.Enabled != nil {
			out[i].Enabled = config.Bool(*p.Enabled)
		}
	}
	return out
}
