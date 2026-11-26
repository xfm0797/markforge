// Package plugin 实现 MarkForge 的插件系统。
//
// 插件分两类：
//
//  1. 内置插件（Go 实现，编译进二进制）：性能好、可访问完整 API，
//     例如 toc、reading-time、sitemap、rss、external-links。
//  2. 进程外插件（任意语言，JSON-RPC over stdio）：跨平台、可热重载、
//     崩溃隔离，适合社区扩展。清单文件 plugins/<name>/plugin.yaml 描述入口命令。
//
// 生命周期钩子：
//
//	init          → 配置加载后
//	beforeBuild   → 内容解析后、渲染前
//	transformHTML → 每篇文章 HTML 渲染后
//	afterBuild    → 全部页面写盘后（可追加文件，如 sitemap.xml）
package plugin

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/markdown"
	"github.com/markforge/markforge/internal/site"
)

// LogFunc 是插件日志回调。
type LogFunc func(level, msg string)

// Hook 名称常量。
const (
	HookInit          = "init"
	HookBeforeBuild   = "beforeBuild"
	HookTransformHTML = "transformHTML"
	HookAfterBuild    = "afterBuild"
)

// Option 描述插件配置项（驱动前端表单）。
type Option struct {
	Key     string `json:"key" yaml:"key"`
	Label   string `json:"label" yaml:"label"`
	Type    string `json:"type" yaml:"type"` // text|number|bool|select|textarea
	Default any    `json:"default" yaml:"default"`
	Help    string `json:"help" yaml:"help"`
}

// Descriptor 是一个插件的完整描述。
type Descriptor struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Options     []Option `json:"options"`
	Priority    int      `json:"-"`

	BeforeBuild   func(*BuildContext) error
	AfterBuild    func(*BuildContext) error
	TransformHTML func(*PageContext) error
	Shortcodes    map[string]markdown.ShortcodeFunc

	// 进程外插件字段
	Command []string `json:"-"`
	Dir     string   `json:"-"`
	// DefaultDisabled 为 true 时，未在 config.yaml 显式启用的插件默认关闭
	// （进程外插件默认关闭，避免 clone 项目后自动执行未知代码）。
	DefaultDisabled bool `json:"defaultDisabled"`
	builtin         bool
	proc            *process
	procMu          sync.Mutex
}

// BuildContext 是构建期钩子的上下文。
type BuildContext struct {
	Config    *config.Config
	Site      *site.Site
	Posts     []*content.Post
	Pages     []*content.Post
	OutputDir string
	// WriteFile 允许插件往输出目录追加文件（路径相对输出目录）。
	WriteFile func(rel string, data []byte) error
	Log       LogFunc
}

// PageContext 是单篇文章 HTML 变换的上下文。
type PageContext struct {
	Config *config.Config
	Post   *content.Post
	HTML   string
}

// Registry 管理所有已加载插件。
//
// 并发约定：items / scIndex / cfg 三者的读写一律在 mu 保护下进行。
// 内部以 Locked 结尾的方法要求调用方已持锁，且不得在其内部再次加锁
// （Go 的 RWMutex 不可重入，嵌套 RLock 在存在等待写锁时会死锁）。
type Registry struct {
	mu      sync.RWMutex
	items   []*Descriptor
	scIndex map[string]markdown.ShortcodeFunc
	log     LogFunc
	cfg     *config.Config
}

// NewRegistry 创建空注册表。
func NewRegistry(log LogFunc) *Registry {
	if log == nil {
		log = func(level, msg string) {}
	}
	r := &Registry{scIndex: map[string]markdown.ShortcodeFunc{}, log: log}
	r.registerBuiltins()
	return r
}

// Register 注册插件（重复注册以先注册者为准）。
func (r *Registry) Register(d *Descriptor) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, it := range r.items {
		if it.Name == d.Name {
			return
		}
	}
	if d.DisplayName == "" {
		d.DisplayName = d.Name
	}
	d.builtin = d.Command == nil
	r.items = append(r.items, d)
	for name, fn := range d.Shortcodes {
		if _, exists := r.scIndex[name]; !exists {
			r.scIndex[name] = fn
		}
	}
	r.rebuildIndexLocked()
}

func (r *Registry) rebuildIndexLocked() {
	sort.SliceStable(r.items, func(i, j int) bool {
		if r.items[i].Priority != r.items[j].Priority {
			return r.items[i].Priority < r.items[j].Priority
		}
		return r.items[i].Name < r.items[j].Name
	})
}

// LookupShortcode 实现 markdown.ShortcodeRegistry。
func (r *Registry) LookupShortcode(name string) (markdown.ShortcodeFunc, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fn, ok := r.scIndex[name]
	return fn, ok
}

// List 返回插件信息列表（供 UI 展示）。
func (r *Registry) List() []*Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Descriptor, len(r.items))
	copy(out, r.items)
	return out
}

// Enabled 判断插件是否被配置启用。
//
// 规则：config.yaml 中显式配置优先；未配置时内置插件默认启用，
// 进程外插件默认关闭（DefaultDisabled），避免自动执行未知代码。
func (r *Registry) Enabled(name string) (config.PluginConfig, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabledLocked(name)
}

// enabledLocked 是 Enabled 的无锁版本，调用方必须已持有 r.mu。
func (r *Registry) enabledLocked(name string) (config.PluginConfig, bool) {
	if r.cfg != nil {
		for _, p := range r.cfg.Plugins {
			if p.Name == name {
				return p, p.IsEnabled()
			}
		}
	}
	for _, d := range r.items {
		if d.Name == name {
			return config.PluginConfig{Name: name}, !d.DefaultDisabled
		}
	}
	return config.PluginConfig{Name: name}, true
}

// SetConfig 注入站点配置（用于读取插件参数）。
func (r *Registry) SetConfig(cfg *config.Config) {
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
}

// Options 返回某个插件的有效参数（默认值 + 用户覆盖）。
func (r *Registry) Options(name string) map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	pc, _ := r.enabledLocked(name)
	out := map[string]any{}
	for _, d := range r.items {
		if d.Name != name {
			continue
		}
		for _, o := range d.Options {
			if o.Default != nil {
				out[o.Key] = o.Default
			}
		}
	}
	for k, v := range pc.Options {
		out[k] = v
	}
	return out
}

// BeforeBuild 依次执行启用的插件钩子。
func (r *Registry) BeforeBuild(ctx *BuildContext) error {
	for _, d := range r.active() {
		if d.BeforeBuild == nil {
			continue
		}
		if err := d.BeforeBuild(ctx); err != nil {
			return fmt.Errorf("插件 %s (beforeBuild): %w", d.Name, err)
		}
		r.log("debug", "插件 "+d.Name+" beforeBuild 完成")
	}
	return nil
}

// TransformHTML 对单篇文章执行 HTML 变换。
func (r *Registry) TransformHTML(ctx *PageContext) error {
	for _, d := range r.active() {
		if d.TransformHTML == nil {
			continue
		}
		if err := d.TransformHTML(ctx); err != nil {
			return fmt.Errorf("插件 %s (transformHTML): %w", d.Name, err)
		}
	}
	return nil
}

// AfterBuild 执行构建后钩子（可写文件）。
func (r *Registry) AfterBuild(ctx *BuildContext) error {
	for _, d := range r.active() {
		if d.AfterBuild == nil {
			continue
		}
		if err := d.AfterBuild(ctx); err != nil {
			return fmt.Errorf("插件 %s (afterBuild): %w", d.Name, err)
		}
	}
	return nil
}

// active 返回已启用且按优先级排序的插件快照。
func (r *Registry) active() []*Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Descriptor, 0, len(r.items))
	for _, d := range r.items {
		if _, ok := r.enabledLocked(d.Name); !ok {
			continue
		}
		out = append(out, d)
	}
	return out
}

// Close 释放进程外插件资源。
func (r *Registry) Close() {
	r.mu.Lock()
	items := append([]*Descriptor(nil), r.items...)
	r.mu.Unlock()
	for _, d := range items {
		if d.proc != nil {
			d.proc.Close()
		}
	}
}

// ---------------------------------------------------------------------------
// 参数读取辅助
// ---------------------------------------------------------------------------

func OptString(m map[string]any, key, def string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
		return fmt.Sprint(v)
	}
	return def
}

func OptInt(m map[string]any, key string, def int) int {
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case int:
			return t
		case int64:
			return int(t)
		case float64:
			return int(t)
		case string:
			var n int
			if _, err := fmt.Sscanf(t, "%d", &n); err == nil {
				return n
			}
		}
	}
	return def
}

func OptBool(m map[string]any, key string, def bool) bool {
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case bool:
			return t
		case string:
			return strings.EqualFold(t, "true") || t == "1"
		}
	}
	return def
}
