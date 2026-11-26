// Package tpl 把主题模板与模板函数组装成可并发执行的渲染引擎。
package tpl

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/theme"
)

// MarkdownFunc 由调用方注入（避免 tpl 依赖 markdown 渲染器实现）。
type MarkdownFunc func(string) (template.HTML, error)

// Engine 是一个可热重载的模板引擎。
type Engine struct {
	theme   *theme.Theme
	cfg     *config.Config
	baseURL *url.URL

	mu        sync.RWMutex
	sets      map[string]*template.Template
	themeVals map[string]any
	md        MarkdownFunc
}

// New 构造引擎并解析全部布局。
func New(th *theme.Theme, cfg *config.Config, md MarkdownFunc) (*Engine, error) {
	e := &Engine{theme: th, cfg: cfg, md: md}
	if cfg.Site.BaseURL != "" {
		if u, err := url.Parse(cfg.Site.BaseURL); err == nil {
			e.baseURL = u
		}
	}
	if err := e.Reload(th); err != nil {
		return nil, err
	}
	return e, nil
}

// Reload 用新主题版本重建模板集合（热加载入口）。
func (e *Engine) Reload(th *theme.Theme) error {
	// 先算出主题参数再解析模板：funcMap 里的 themeParam/themeBool 会在解析期
	// 捕获这份快照。若放到解析之后再赋值，模板拿到的永远是空表，
	// 所有可视化配置项都会静默失效（只有模板里写死的默认值生效）。
	vals := th.Defaults()
	for k, v := range e.cfg.Theme.Params {
		vals[k] = v
	}

	sets := make(map[string]*template.Template, len(th.Layouts))
	partials := make([]string, 0, 8)
	for name := range th.Layouts {
		if strings.HasPrefix(name, "partials/") {
			partials = append(partials, name)
		}
	}
	sort.Strings(partials)

	for name, src := range th.Layouts {
		if name == "base" || strings.HasPrefix(name, "partials/") {
			continue
		}
		holder := &tplHolder{}
		root := template.New(name).Funcs(e.funcMap(holder, vals))
		for _, pname := range partials {
			short := strings.TrimPrefix(pname, "partials/")
			if _, err := root.New(pname).Parse(th.Layouts[pname]); err != nil {
				return fmt.Errorf("解析 %s 失败: %w", pname, err)
			}
			if _, err := root.New(short).Parse(th.Layouts[pname]); err != nil {
				return fmt.Errorf("解析 %s 失败: %w", short, err)
			}
		}
		// 注意：base.html 的文件模板名不能与它内部 {{define "base"}} 同名，
		// 否则该模板会因文件体为空而处于 "incomplete template" 状态。
		if _, err := root.New("__base_file__").Parse(th.Layouts["base"]); err != nil {
			return fmt.Errorf("解析 base.html 失败: %w", err)
		}
		// 布局文件统一注册为 __layout__：若直接用布局文件名作为模板名，
		// 文件以 {{define}} 开头时会得到一个没有 body 的 "incomplete template"。
		if _, err := root.New("__layout__").Parse(src); err != nil {
			return fmt.Errorf("解析布局 %s 失败: %w", name, err)
		}
		holder.t = root
		// 预解析 partial 句柄：执行期 partial 函数不再走模板名字表的加锁查找。
		holder.partials = make(map[string]*template.Template, len(partials)*2)
		for _, pname := range partials {
			short := strings.TrimPrefix(pname, "partials/")
			if t := root.Lookup(pname); t != nil {
				holder.partials[pname] = t
				holder.partials[short] = t
			}
		}
		sets[name] = root
	}

	e.mu.Lock()
	e.theme = th
	e.sets = sets
	e.themeVals = vals
	e.mu.Unlock()
	return nil
}

// Theme 返回当前主题。
func (e *Engine) Theme() *theme.Theme {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.theme
}

// ThemeParams 返回主题参数（默认值 + 用户配置）。
func (e *Engine) ThemeParams() map[string]any { return e.themeVals }

// HasLayout 判断布局是否存在。
func (e *Engine) HasLayout(name string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	_, ok := e.sets[name]
	return ok
}

// Render 执行指定布局。
func (e *Engine) Render(layout string, data any) ([]byte, error) {
	e.mu.RLock()
	t, ok := e.sets[layout]
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("布局 %q 不存在", layout)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "__layout__", data); err != nil {
		return nil, fmt.Errorf("渲染布局 %s 失败: %w", layout, err)
	}
	return buf.Bytes(), nil
}

// BasePath 返回站点部署在子路径时的前缀（GitHub Pages 项目站点常见）。
func (e *Engine) BasePath() string {
	if e.baseURL == nil {
		return ""
	}
	p := strings.TrimSuffix(e.baseURL.Path, "/")
	if p == "" || p == "/" {
		return ""
	}
	return p
}

func (e *Engine) assetURL(p string) string {
	p = strings.TrimPrefix(p, "/")
	if strings.HasPrefix(p, "assets/") {
		return e.BasePath() + "/" + p
	}
	return e.themeAssetPath(p)
}

func (e *Engine) themeAssetPath(p string) string {
	// 热重载会替换 e.theme，这里取快照避免渲染期读到写了一半的指针。
	e.mu.RLock()
	th := e.theme
	e.mu.RUnlock()
	// theme.AssetURL 已带 query 指纹
	return e.BasePath() + th.AssetURL(p)
}

func (e *Engine) relURL(p string) string {
	if p == "" {
		return e.BasePath() + "/"
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "//") {
		return p
	}
	return e.BasePath() + "/" + strings.TrimPrefix(p, "/")
}

func (e *Engine) absURL(p string) string {
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		return p
	}
	base := strings.TrimSuffix(e.cfg.Site.BaseURL, "/")
	if e.baseURL != nil {
		// BaseURL 可能带子路径，absURL 只取 scheme://host
		base = e.baseURL.Scheme + "://" + e.baseURL.Host
	}
	if base == "" {
		return e.relURL(p)
	}
	return base + "/" + strings.TrimPrefix(p, "/")
}
