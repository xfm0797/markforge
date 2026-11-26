package build

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuiltinThemesRender 用同一份内容分别构建两个内置主题。
//
// 这是主题机制的"第二用户"测试：只有一个主题时，模板层的隐含假设（比如
// 一定存在 post.html、asset 引用一定有效）永远不会被证伪。
func TestBuiltinThemesRender(t *testing.T) {
	cases := []struct {
		theme  string
		params map[string]any
		// markers 在首页中必须出现的片段
		markers []string
	}{
		{"paper", nil, []string{`class="post-card"`, "css/style.css"}},
		{
			theme:  "minimal",
			params: map[string]any{"accent": "#123456", "showDates": false},
			// 主题参数必须真的进入模板：曾经因为 funcMap 在参数合并之前构建，
			// 所有配置项都静默退回写死的默认值。
			markers: []string{`class="rows"`, "css/minimal.css", "--accent: #123456", `data-dates="false"`},
		},
	}

	for _, c := range cases {
		c := c
		t.Run(c.theme, func(t *testing.T) {
			b, root := testBuilder(t)
			b.Cfg.Theme.Name = c.theme
			if c.params != nil {
				b.Cfg.Theme.Params = c.params
			}

			res, err := b.Build(context.Background())
			if err != nil {
				t.Fatalf("用主题 %s 构建失败: %v", c.theme, err)
			}
			if res.Posts != 4 {
				t.Errorf("文章数应为 4，实际 %d", res.Posts)
			}
			for _, w := range res.Warnings {
				if strings.HasPrefix(w, "主题 ") {
					t.Errorf("主题校验产生警告: %s", w)
				}
			}

			out := filepath.Join(root, "dist")
			mustContain(t, filepath.Join(out, "index.html"), c.markers...)
			mustContain(t, filepath.Join(out, "2026", "10", "markdown-guide", "index.html"), "chroma")
			mustContain(t, filepath.Join(out, "archives", "index.html"), "2026")

			// 自定义变量必须排在样式表之后：同优先级下后出现的声明才生效，
			// 否则主题自带的 :root { --accent } 会盖掉用户配置。
			page, err := os.ReadFile(filepath.Join(out, "index.html"))
			if err != nil {
				t.Fatal(err)
			}
			cssAt, accentAt := strings.Index(string(page), ".css"), strings.Index(string(page), "--accent")
			if cssAt < 0 || accentAt < 0 || cssAt > accentAt {
				t.Errorf("样式表应在自定义变量之前（css@%d accent@%d）", cssAt, accentAt)
			}

			// 主题资源必须真的被复制进产物，否则页面上的 CSS 链接是 404
			if _, err := os.Stat(filepath.Join(out, "assets", "css", "minimal.css")); c.theme == "minimal" && err != nil {
				t.Errorf("minimal 主题样式未复制: %v", err)
			}
		})
	}
}
