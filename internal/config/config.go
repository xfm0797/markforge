// Package config 定义 MarkForge 站点的配置模型，并负责 config.yaml 的加载、
// 默认值填充、校验与回写。
//
// 设计要点：
//  1. 配置文件是「唯一事实来源」（single source of truth）：GUI 里修改的每一项
//     都会落在 config.yaml 上，CLI 与 GUI 因此天然保持一致；
//  2. 加载时先填充默认值再校验，保证老版本配置文件可以平滑升级；
//  3. 所有结构体同时带 yaml 与 json tag，可直接作为 RPC 的返回结构给前端使用。
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// FileName 是站点配置文件的固定文件名。
const FileName = "config.yaml"

// Config 是站点级配置的根对象。
type Config struct {
	Site    SiteConfig     `yaml:"site" json:"site"`
	Build   BuildConfig    `yaml:"build" json:"build"`
	Server  ServerConfig   `yaml:"server" json:"server"`
	Theme   ThemeConfig    `yaml:"theme" json:"theme"`
	Plugins []PluginConfig `yaml:"plugins" json:"plugins"`
	Deploy  DeployConfig   `yaml:"deploy" json:"deploy"`
	Menus   []MenuConfig   `yaml:"menus" json:"menus"`
	Params  map[string]any `yaml:"params" json:"params"`
}

// SiteConfig 描述站点元信息，主题中通过 .Site 访问。
type SiteConfig struct {
	Title       string   `yaml:"title" json:"title"`
	Subtitle    string   `yaml:"subtitle" json:"subtitle"`
	Description string   `yaml:"description" json:"description"`
	BaseURL     string   `yaml:"baseURL" json:"baseURL"`
	Language    string   `yaml:"language" json:"language"`
	Author      string   `yaml:"author" json:"author"`
	Email       string   `yaml:"email" json:"email"`
	Keywords    []string `yaml:"keywords" json:"keywords"`
	Timezone    string   `yaml:"timezone" json:"timezone"`
	Logo        string   `yaml:"logo" json:"logo"`
	Favicon     string   `yaml:"favicon" json:"favicon"`
	Footer      string   `yaml:"footer" json:"footer"`
}

// BuildConfig 控制内容目录与构建行为。
type BuildConfig struct {
	ContentDir string `yaml:"contentDir" json:"contentDir"`
	StaticDir  string `yaml:"staticDir" json:"staticDir"`
	OutputDir  string `yaml:"outputDir" json:"outputDir"`
	// Permalink 支持 :year :month :day :hour :minute :slug :title :category :filename 占位符。
	Permalink      string `yaml:"permalink" json:"permalink"`
	Paginate       int    `yaml:"paginate" json:"paginate"`
	Drafts         bool   `yaml:"drafts" json:"drafts"`
	Future         bool   `yaml:"future" json:"future"`
	Highlight      bool   `yaml:"highlight" json:"highlight"`
	HighlightStyle string `yaml:"highlightStyle" json:"highlightStyle"`
	Parallel       int    `yaml:"parallel" json:"parallel"`
	// CleanOutput 构建前清空输出目录（默认 true）。
	CleanOutput bool `yaml:"cleanOutput" json:"cleanOutput"`
	// Incremental 开启内容哈希增量构建。
	Incremental bool `yaml:"incremental" json:"incremental"`
}

// ServerConfig 控制本地开发服务器。
type ServerConfig struct {
	Host        string `yaml:"host" json:"host"`
	Port        int    `yaml:"port" json:"port"`
	LiveReload  bool   `yaml:"liveReload" json:"liveReload"`
	OpenBrowser bool   `yaml:"openBrowser" json:"openBrowser"`
	// DraftMode 为 true 时本地预览包含草稿（仅本地可见，永不进入 dist 部署产物）。
	DraftMode bool `yaml:"draftMode" json:"draftMode"`
}

// ThemeConfig 描述当前启用的主题及其参数。
type ThemeConfig struct {
	Name   string         `yaml:"name" json:"name"`
	Params map[string]any `yaml:"params" json:"params"`
}

// PluginConfig 描述单个插件的启用状态与参数。
type PluginConfig struct {
	Name    string         `yaml:"name" json:"name"`
	Enabled *bool          `yaml:"enabled" json:"enabled"`
	Options map[string]any `yaml:"options" json:"options"`
}

// IsEnabled 返回插件是否启用（默认启用）。
func (p PluginConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

// Bool 返回可安全取地址的布尔值，便于构造 *bool。
func Bool(v bool) *bool { return &v }

// MenuConfig 描述导航菜单项。
type MenuConfig struct {
	Name   string `yaml:"name" json:"name"`
	URL    string `yaml:"url" json:"url"`
	Weight int    `yaml:"weight" json:"weight"`
	Icon   string `yaml:"icon" json:"icon"`
}

// DeployConfig 保存部署目标与各平台参数（Token 不落盘，见 internal/credentials）。
type DeployConfig struct {
	Target     string           `yaml:"target" json:"target"`
	GitHub     GitHubTarget     `yaml:"github" json:"github"`
	Cloudflare CloudflareTarget `yaml:"cloudflare" json:"cloudflare"`
	Netlify    NetlifyTarget    `yaml:"netlify" json:"netlify"`
	Vercel     VercelTarget     `yaml:"vercel" json:"vercel"`
}

// GitHubTarget 对应 GitHub Pages。
type GitHubTarget struct {
	Owner  string `yaml:"owner" json:"owner"`
	Repo   string `yaml:"repo" json:"repo"`
	Branch string `yaml:"branch" json:"branch"`
	// Domain 自定义域名，写入 dist/CNAME。
	Domain string `yaml:"domain" json:"domain"`
	// CommitMessage 支持 {date} 占位符。
	CommitMessage string `yaml:"commitMessage" json:"commitMessage"`
	// APIBase 允许指向 GitHub Enterprise，测试时可指向 httptest。
	APIBase string `yaml:"apiBase" json:"apiBase"`
}

// CloudflareTarget 对应 Cloudflare Pages（Direct Upload）。
type CloudflareTarget struct {
	AccountID   string `yaml:"accountId" json:"accountId"`
	ProjectName string `yaml:"projectName" json:"projectName"`
	Branch      string `yaml:"branch" json:"branch"`
	Domain      string `yaml:"domain" json:"domain"`
	APIBase     string `yaml:"apiBase" json:"apiBase"`
}

// NetlifyTarget 对应 Netlify。
type NetlifyTarget struct {
	SiteID  string `yaml:"siteId" json:"siteId"`
	Domain  string `yaml:"domain" json:"domain"`
	APIBase string `yaml:"apiBase" json:"apiBase"`
}

// VercelTarget 对应 Vercel。
type VercelTarget struct {
	Project string `yaml:"project" json:"project"`
	TeamID  string `yaml:"teamId" json:"teamId"`
	Domain  string `yaml:"domain" json:"domain"`
	APIBase string `yaml:"apiBase" json:"apiBase"`
}

// Default 返回一份可直接使用的默认配置。
func Default() *Config {
	return &Config{
		Site: SiteConfig{
			Title:       "我的 MarkForge 站点",
			Subtitle:    "用 Markdown 写，用 Go 构建",
			Description: "一个由 MarkForge 生成的静态站点。",
			BaseURL:     "http://localhost:4000",
			Language:    "zh-CN",
			Author:      "",
			Timezone:    "Asia/Shanghai",
			Footer:      "Powered by MarkForge",
		},
		Build: BuildConfig{
			ContentDir:     "content",
			StaticDir:      "static",
			OutputDir:      "dist",
			Permalink:      "/:year/:month/:slug/",
			Paginate:       10,
			Highlight:      true,
			HighlightStyle: "github",
			CleanOutput:    true,
			Incremental:    true,
		},
		Server: ServerConfig{
			Host:        "127.0.0.1",
			Port:        4000,
			LiveReload:  true,
			OpenBrowser: true,
		},
		Theme: ThemeConfig{
			Name:   "paper",
			Params: map[string]any{},
		},
		Plugins: []PluginConfig{
			{Name: "toc", Options: map[string]any{"minLevel": 2, "maxLevel": 4}},
			{Name: "reading-time"},
			{Name: "sitemap"},
			{Name: "rss"},
			{Name: "external-links"},
		},
		Deploy: DeployConfig{
			Target:     "github",
			GitHub:     GitHubTarget{Branch: "gh-pages", CommitMessage: "chore: deploy {date}"},
			Cloudflare: CloudflareTarget{Branch: "main"},
			Vercel:     VercelTarget{},
		},
		Menus: []MenuConfig{
			{Name: "首页", URL: "/", Weight: 1},
			{Name: "归档", URL: "/archives/", Weight: 2},
			{Name: "关于", URL: "/about/", Weight: 3},
		},
		Params: map[string]any{
			"math":        true,
			"copyButton":  true,
			"socialLinks": []any{},
		},
	}
}

// ApplyDefaults 为缺失字段填充默认值（对零值生效，不覆盖用户显式配置）。
func (c *Config) ApplyDefaults() {
	d := Default()
	if c.Site.Title == "" {
		c.Site.Title = d.Site.Title
	}
	if c.Site.Language == "" {
		c.Site.Language = d.Site.Language
	}
	if c.Site.Timezone == "" {
		c.Site.Timezone = d.Site.Timezone
	}
	if c.Build.ContentDir == "" {
		c.Build.ContentDir = d.Build.ContentDir
	}
	if c.Build.StaticDir == "" {
		c.Build.StaticDir = d.Build.StaticDir
	}
	if c.Build.OutputDir == "" {
		c.Build.OutputDir = d.Build.OutputDir
	}
	if c.Build.Permalink == "" {
		c.Build.Permalink = d.Build.Permalink
	}
	if c.Build.Paginate <= 0 {
		c.Build.Paginate = d.Build.Paginate
	}
	if c.Build.HighlightStyle == "" {
		c.Build.HighlightStyle = d.Build.HighlightStyle
	}
	if c.Build.Parallel <= 0 {
		c.Build.Parallel = runtimeWorkers()
	}
	if c.Server.Host == "" {
		c.Server.Host = d.Server.Host
	}
	if c.Server.Port == 0 {
		c.Server.Port = d.Server.Port
	}
	if c.Theme.Name == "" {
		c.Theme.Name = d.Theme.Name
	}
	if c.Theme.Params == nil {
		c.Theme.Params = map[string]any{}
	}
	if c.Params == nil {
		c.Params = map[string]any{}
	}
	if c.Deploy.Target == "" {
		c.Deploy.Target = d.Deploy.Target
	}
	if c.Deploy.GitHub.Branch == "" {
		c.Deploy.GitHub.Branch = "gh-pages"
	}
	if c.Deploy.GitHub.CommitMessage == "" {
		c.Deploy.GitHub.CommitMessage = "chore: deploy {date}"
	}
	if c.Deploy.Cloudflare.Branch == "" {
		c.Deploy.Cloudflare.Branch = "main"
	}
	if len(c.Menus) == 0 {
		c.Menus = d.Menus
	}
}

// Validate 校验配置的合法性，返回可读的错误列表。
func (c *Config) Validate() error {
	var errs []string
	if strings.TrimSpace(c.Site.Title) == "" {
		errs = append(errs, "site.title 不能为空")
	}
	if strings.TrimSpace(c.Build.Permalink) == "" {
		errs = append(errs, "build.permalink 不能为空")
	}
	if !strings.HasPrefix(c.Build.Permalink, "/") {
		errs = append(errs, "build.permalink 必须以 / 开头")
	}
	if c.Build.Paginate < 1 {
		errs = append(errs, "build.paginate 必须大于 0")
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		errs = append(errs, "server.port 必须在 1-65535 之间")
	}
	if c.Site.BaseURL != "" && !strings.HasPrefix(c.Site.BaseURL, "http") {
		errs = append(errs, "site.baseURL 必须以 http(s):// 开头")
	}
	if len(errs) > 0 {
		return errors.New("配置校验失败：" + strings.Join(errs, "；"))
	}
	return nil
}

// Load 从站点根目录读取 config.yaml。
func Load(root string) (*Config, error) {
	path := filepath.Join(root, FileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置失败 %s: %w", path, err)
	}
	return Parse(data)
}

// Parse 解析配置字节并填充默认值、执行校验。
func Parse(data []byte) (*Config, error) {
	// 布尔项没有「未设置」状态，零值 false 与默认值 true 语义相反
	// （highlight / incremental / liveReload 默认都开启）。因此先给这些字段
	// 播种默认值再解码：配置文件里显式写出的 false 仍然会覆盖。
	d := Default()
	cfg := &Config{
		Build: BuildConfig{
			Highlight:   d.Build.Highlight,
			CleanOutput: d.Build.CleanOutput,
			Incremental: d.Build.Incremental,
		},
		Server: ServerConfig{
			LiveReload:  d.Server.LiveReload,
			OpenBrowser: d.Server.OpenBrowser,
		},
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析 config.yaml 失败: %w", err)
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Marshal 将配置序列化为 YAML（带头部注释）。
func (c *Config) Marshal() ([]byte, error) {
	var b strings.Builder
	b.WriteString("# MarkForge 站点配置 —— 由图形界面或手工编辑，二者双向同步。\n")
	b.WriteString("# 修改后在「本地预览」中会自动触发增量构建。\n\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// Save 原子写回 config.yaml。
//
// 临时文件必须唯一且带 .tmp 后缀：固定名字会让 GUI 与文件监听/CLI 同时保存时
// 互相截断，而 .tmp 后缀会被 Watcher 忽略，不会触发多余重建。
func (c *Config) Save(root string) error {
	data, err := c.Marshal()
	if err != nil {
		return err
	}
	path := filepath.Join(root, FileName)
	tmp, err := os.CreateTemp(root, ".config-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Clone 返回深拷贝，避免运行时并发读写同一份配置。
func (c *Config) Clone() *Config {
	data, err := yaml.Marshal(c)
	if err != nil {
		cp := *c
		return &cp
	}
	out := &Config{}
	if err := yaml.Unmarshal(data, out); err != nil {
		cp := *c
		return &cp
	}
	return out
}

// Abs 返回相对站点根目录的绝对路径。
func (c *Config) Abs(root, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(root, rel)
}

// mu 保护全局默认配置的读写（供测试注入并行度）。
var mu sync.Mutex
var workersOverride int

// SetWorkers 允许测试注入固定并行度。
func SetWorkers(n int) {
	mu.Lock()
	defer mu.Unlock()
	workersOverride = n
}

func runtimeWorkers() int {
	mu.Lock()
	defer mu.Unlock()
	if workersOverride > 0 {
		return workersOverride
	}
	n := numCPU()
	if n < 2 {
		return 2
	}
	if n > 16 {
		return 16
	}
	return n
}
