package theme

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 主题校验说明
//
// 主题是用户可直接魔改的目录，出错方式往往不是"构建失败"，而是"构建成功但页面
// 不对"：少一个 post.html 就把文章渲染成列表页，select 忘了写 options 就得到
// 一个空下拉框。这些都不会抛错，只会让人怀疑框架有 bug。
//
// 因此把可判定的问题集中成 Validate()，由构建入口转成警告（不阻断），
// 让问题出现在日志里而不是用户脸上。

var validFieldTypes = map[string]bool{
	"text": true, "textarea": true, "bool": true,
	"color": true, "select": true, "number": true,
}

var colorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// assetRefRe 匹配模板里的 asset "..." 调用。
var assetRefRe = regexp.MustCompile(`asset\s+"([^"]+)"`)

// Validate 检查主题完整性与 theme.yaml 配置项 schema，返回可读的问题列表。
func (t *Theme) Validate() []string {
	var out []string
	add := func(format string, args ...any) {
		out = append(out, fmt.Sprintf(format, args...))
	}

	// ---- 必需布局 ----
	for _, k := range []string{"post", "page"} {
		if _, ok := t.Layouts[k]; !ok {
			add("缺少 layouts/%s.html：该类页面无法生成（可用 single.html 作为替代名）", k)
		}
	}
	if _, ok := t.Layouts["archive"]; !ok {
		add("缺少 layouts/archive.html：/archives/ 将无法生成")
	}
	if _, ok := t.Layouts["404"]; !ok {
		add("缺少 layouts/404.html：站点不会产出 404 页面")
	}

	// ---- 元信息 ----
	if strings.TrimSpace(t.DisplayName) == "" {
		add("theme.yaml 未填写 displayName，界面将显示主题目录名")
	}
	if strings.TrimSpace(t.Version) == "" {
		add("theme.yaml 未填写 version")
	}

	// ---- 配置项 schema ----
	seen := map[string]int{}
	for i, f := range t.Config {
		pos := fmt.Sprintf("第 %d 个配置项", i+1)
		key := strings.TrimSpace(f.Key)
		if key == "" {
			add("%s缺少 key", pos)
			continue
		}
		if prev, dup := seen[key]; dup {
			add("配置项 key %q 重复（第 %d 与第 %d 项）", key, prev+1, i+1)
		}
		seen[key] = i
		if strings.TrimSpace(f.Label) == "" {
			add("配置项 %q 缺少 label", key)
		}
		if !validFieldTypes[f.Type] {
			add("配置项 %q 的 type %q 不受支持（可选 text/textarea/bool/color/select/number）", key, f.Type)
			continue
		}
		switch f.Type {
		case "select":
			if len(f.Options) == 0 {
				add("配置项 %q 是 select 但没有 options", key)
			}
			for j, o := range f.Options {
				if o.Value == "" {
					add("配置项 %q 的第 %d 个选项缺少 value", key, j+1)
				}
			}
		case "color":
			if s, ok := f.Default.(string); ok && s != "" && !colorRe.MatchString(s) {
				add("配置项 %q 的默认值 %q 不是合法颜色（应为 #rgb 或 #rrggbb）", key, s)
			}
		case "number":
			if f.Default != nil {
				if _, ok := toFloat(f.Default); !ok {
					add("配置项 %q 的默认值 %v 不是数字", key, f.Default)
				}
			}
			if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
				add("配置项 %q 的 min 大于 max", key)
			}
		}
		// 默认值类型与控件不匹配是更隐蔽的坑：模板里 themeBool 会静默取默认值。
		if f.Default != nil && f.Type == "bool" {
			if _, ok := f.Default.(bool); !ok {
				add("配置项 %q 是 bool 但默认值不是布尔值", key)
			}
		}
	}

	// ---- 模板引用的静态资源 ----
	layoutNames := make([]string, 0, len(t.Layouts))
	for name := range t.Layouts {
		layoutNames = append(layoutNames, name)
	}
	sort.Strings(layoutNames)
	for _, name := range layoutNames {
		for _, m := range assetRefRe.FindAllStringSubmatch(t.Layouts[name], -1) {
			rel := m[1]
			if _, ok := t.AssetHash[rel]; !ok {
				add("layouts/%s.html 引用了不存在的资源 assets/%s", name, rel)
			}
		}
	}

	sort.Strings(out)
	return out
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}
