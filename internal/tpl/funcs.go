package tpl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/site"
	"github.com/markforge/markforge/internal/theme"
)

// funcMap 构造模板函数表。
//
// holder 用于在解析完成后回填模板集合，使 partial 能在执行期解析到同一集合，
// 同时保证每个布局拥有独立的 holder（并发渲染安全）。
func (e *Engine) funcMap(holder *tplHolder, params map[string]any) template.FuncMap {
	return template.FuncMap{
		// ---- 片段与资源 ----
		"partial": func(name string, data any) (template.HTML, error) {
			t := holder.partialFor(name)
			if t == nil {
				return "", fmt.Errorf("partial %q: 模板不存在", name)
			}
			// 直接 Execute 而非 ExecuteTemplate：后者每次都要加锁查名字表，
			// 而 partial 在一篇文章里会被调用上百次（列表卡片、分页等）。
			var buf bytes.Buffer
			if err := t.Execute(&buf, data); err != nil {
				return "", fmt.Errorf("partial %q: %w", name, err)
			}
			return template.HTML(buf.String()), nil
		},
		"asset": func(p string) string { return e.assetURL(p) },
		"themeBool": func(key string, def bool) bool {
			if v, ok := params[key]; ok {
				switch t := v.(type) {
				case bool:
					return t
				case string:
					return t == "true" || t == "1"
				}
			}
			return def
		},
		"themeString": func(key, def string) string {
			if v, ok := params[key]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
			}
			return def
		},
		"slug": func(v any) string { return site.Slugify(fmt.Sprint(v)) },
		"themeParam": func(key string, def ...any) any {
			if v, ok := params[key]; ok {
				return v
			}
			if len(def) > 0 {
				return def[0]
			}
			return ""
		},

		// ---- 安全类型 ----
		"safeHTML": func(s any) template.HTML { return template.HTML(fmt.Sprint(s)) },
		"safeURL":  func(s any) template.URL { return template.URL(fmt.Sprint(s)) },
		"safeJS":   func(s any) template.JS { return template.JS(fmt.Sprint(s)) },
		"safeCSS":  func(s any) template.CSS { return template.CSS(fmt.Sprint(s)) },

		// ---- 数据结构 ----
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
		"list":  func(v ...any) []any { return v },
		"slice": func(v any, start, end int) (any, error) { return sliceAny(v, start, end) },
		"get": func(m any, key string, def ...any) any {
			if mm, ok := m.(map[string]any); ok {
				if v, ok := mm[key]; ok {
					return v
				}
			}
			if mm, ok := m.(map[string]string); ok {
				if v, ok := mm[key]; ok {
					return v
				}
			}
			if len(def) > 0 {
				return def[0]
			}
			return ""
		},
		"json": func(v any) (template.JS, error) {
			b, err := json.Marshal(v)
			return template.JS(b), err
		},

		// ---- 字符串 ----
		"upper":     strings.ToUpper,
		"lower":     strings.ToLower,
		"title":     strings.Title, //nolint:staticcheck // 与 Hugo 语义接近，保留
		"trim":      strings.TrimSpace,
		"hasPrefix": strings.HasPrefix,
		"hasSuffix": strings.HasSuffix,
		"contains":  strings.Contains,
		"replace":   strings.ReplaceAll,
		"split":     strings.Split,
		"join":      func(sep string, v any) string { return joinAny(sep, v) },
		"delimit":   func(v any, sep string) string { return joinAny(sep, v) },
		"truncate": func(n int, s string) string {
			r := []rune(s)
			if len(r) <= n {
				return s
			}
			return string(r[:n]) + "…"
		},
		"stripHTML": func(s any) string { return stripTags(fmt.Sprint(s)) },
		"default": func(def, v any) any {
			if isEmpty(v) {
				return def
			}
			return v
		},

		// ---- 时间 ----
		"now": time.Now,
		"dateFormat": func(layout string, v any) string {
			t, ok := toTime(v)
			if !ok {
				return ""
			}
			if alias, ok := dateLayouts[layout]; ok {
				layout = alias
			}
			return t.Format(layout)
		},
		"humanDate": humanDate,
		"isoDate": func(v any) string {
			if t, ok := toTime(v); ok {
				return t.Format(time.RFC3339)
			}
			return ""
		},

		// ---- 集合 ----
		"first": func(n int, v any) any { return firstN(n, v) },
		"limit": func(n int, v any) any { return firstN(n, v) },
		"where": where,
		"whereTag": func(tag string, posts any) any {
			return filterPosts(posts, func(p reflect.Value) bool {
				got := p.Elem().FieldByName("FrontMatter").FieldByName("Tags")
				return sliceContainsFold(got, tag)
			})
		},
		"whereCategory": func(cat string, posts any) any {
			return filterPosts(posts, func(p reflect.Value) bool {
				got := p.Elem().FieldByName("FrontMatter").FieldByName("Categories")
				return sliceContainsFold(got, cat)
			})
		},
		"seq": func(n int) []int {
			out := make([]int, 0, n)
			for i := 1; i <= n; i++ {
				out = append(out, i)
			}
			return out
		},

		// ---- 数学/分页 ----
		"add": func(a, b int) int { return a + b },
		"sub": func(a, b int) int { return a - b },
		"pct": func(a, b int) int {
			if b == 0 {
				return 0
			}
			return a * 100 / b
		},

		// ---- URL ----
		"relURL": e.relURL,
		"absURL": e.absURL,
		"urljoin": func(parts ...string) string {
			out := ""
			for _, p := range parts {
				if p == "" {
					continue
				}
				if out == "" {
					out = p
					continue
				}
				out = strings.TrimRight(out, "/") + "/" + strings.TrimLeft(p, "/")
			}
			return out
		},
		"theme": func() *theme.Theme { return e.theme },
	}
}

type tplHolder struct {
	t *template.Template
	// partials 在解析期一次性建立（name → 已解析模板），执行期只读，
	// 因此并发渲染不需要加锁。
	partials map[string]*template.Template
}

func (h *tplHolder) get() *template.Template { return h.t }

// partialFor 返回预解析的 partial 模板，别名容错：
// 主题里 partial "post-card" 与 partial "partials/post-card" 都可用。
func (h *tplHolder) partialFor(name string) *template.Template {
	if h.partials == nil {
		return nil
	}
	if t, ok := h.partials[name]; ok {
		return t
	}
	return h.partials["partials/"+name]
}

var dateLayouts = map[string]string{
	"date":     "2006-01-02",
	"datetime": "2006-01-02 15:04",
	"full":     "2006-01-02 15:04:05",
	"rfc3339":  time.RFC3339,
	"cn":       "2006年01月02日",
	"short":    "01-02",
	"year":     "2006",
}

func toTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		return t, !t.IsZero()
	case *time.Time:
		if t == nil {
			return time.Time{}, false
		}
		return *t, !t.IsZero()
	case string:
		for _, l := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
			if tt, err := time.ParseInLocation(l, t, time.Local); err == nil {
				return tt, true
			}
		}
	case int64:
		return time.Unix(t, 0), true
	case int:
		return time.Unix(int64(t), 0), true
	}
	return time.Time{}, false
}

func humanDate(v any) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < 0:
		return t.Format("2006-01-02")
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Ptr, reflect.Interface:
		return rv.IsNil()
	case reflect.Bool:
		return !rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() == 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() == 0
	}
	return false
}

func sliceAny(v any, start, end int) (any, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return nil, fmt.Errorf("slice 需要切片类型，得到 %T", v)
	}
	n := rv.Len()
	if start < 0 {
		start = 0
	}
	if end > n || end <= 0 {
		end = n
	}
	if start > end {
		start = end
	}
	return rv.Slice(start, end).Interface(), nil
}

func firstN(n int, v any) any {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return v
	}
	if n > rv.Len() {
		n = rv.Len()
	}
	if n < 0 {
		n = 0
	}
	return rv.Slice(0, n).Interface()
}

func joinAny(sep string, v any) string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return fmt.Sprint(v)
	}
	parts := make([]string, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		parts = append(parts, fmt.Sprint(rv.Index(i).Interface()))
	}
	return strings.Join(parts, sep)
}

func stripTags(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '<':
			depth++
		case r == '>':
			if depth > 0 {
				depth--
			}
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

func sliceContainsFold(rv reflect.Value, target string) bool {
	if rv.Kind() != reflect.Slice {
		return false
	}
	for i := 0; i < rv.Len(); i++ {
		if strings.EqualFold(fmt.Sprint(rv.Index(i).Interface()), target) {
			return true
		}
	}
	return false
}

func filterPosts(posts any, keep func(reflect.Value) bool) any {
	rv := reflect.ValueOf(posts)
	if rv.Kind() != reflect.Slice {
		return posts
	}
	out := reflect.MakeSlice(rv.Type(), 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		el := rv.Index(i)
		if el.Kind() == reflect.Ptr && !el.IsNil() && keep(el) {
			out = reflect.Append(out, el)
		}
	}
	return out.Interface()
}

// where 按结构体字段过滤切片，例如 {{ range where .Site.Posts "Draft" false }}。
func where(list any, field string, value any) any {
	rv := reflect.ValueOf(list)
	if rv.Kind() != reflect.Slice {
		return list
	}
	out := reflect.MakeSlice(rv.Type(), 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		el := rv.Index(i)
		target := el
		if target.Kind() == reflect.Ptr {
			if target.IsNil() {
				continue
			}
			target = target.Elem()
		}
		f := target.FieldByName(field)
		if !f.IsValid() {
			if m, ok := target.Interface().(map[string]any); ok {
				if strings.EqualFold(fmt.Sprint(m[field]), fmt.Sprint(value)) {
					out = reflect.Append(out, el)
				}
			}
			continue
		}
		switch f.Kind() {
		case reflect.Slice:
			if sliceContainsFold(f, fmt.Sprint(value)) {
				out = reflect.Append(out, el)
			}
		default:
			if strings.EqualFold(fmt.Sprint(f.Interface()), fmt.Sprint(value)) {
				out = reflect.Append(out, el)
			}
		}
	}
	return out.Interface()
}
