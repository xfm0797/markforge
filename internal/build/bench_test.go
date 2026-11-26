package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/theme"
)

// genSite 在临时目录生成一个含 n 篇文章的站点（自带主题），用于基准测试。
func genSite(b *testing.B, n int) string {
	b.Helper()
	root := b.TempDir()
	for _, d := range []string{"content/posts", "content/pages", "static/uploads"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			b.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Site.BaseURL = "https://example.com"
	if err := cfg.Save(root); err != nil {
		b.Fatal(err)
	}
	repoThemes, err := filepath.Abs("../../themes")
	if err != nil {
		b.Fatal(err)
	}
	// 主题目录通过 Loader 指定，配置里只放主题名。
	_ = repoThemes
	body := "## 小节\n\n" + "这是一段正文内容，用于模拟真实文章的渲染开销。" +
		"\n\n```go\nfunc main() { println(\"hi\") }\n```\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n- 项一\n- 项二\n\n$$ E = mc^2 $$\n"
	for i := 0; i < n; i++ {
		fm := fmt.Sprintf("---\ntitle: 基准文章 %d\ndate: %s\ntags: [t%d, 通用]\n---\n\n",
			i, time.Now().Add(-time.Duration(i)*time.Hour).Format("2006-01-02 15:04:05"), i%20)
		p := filepath.Join(root, "content", "posts", fmt.Sprintf("bench-%03d.md", i))
		if err := os.WriteFile(p, []byte(fm+body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

// BenchmarkBuild300 衡量"无内容变化时重新构建"的开销，
// 也就是开发服务器每次文件变更触发的路径（Markdown 全部命中缓存）。
func BenchmarkBuild300(b *testing.B) {
	root := genSite(b, 300)
	cfg, err := config.Load(root)
	if err != nil {
		b.Fatal(err)
	}
	reg := plugin.NewRegistry(nil)
	reg.SetConfig(cfg)
	repoThemes, err := filepath.Abs("../../themes")
	if err != nil {
		b.Fatal(err)
	}
	bd := New(root, cfg, reg, &theme.Loader{Dir: repoThemes})
	if _, err := bd.Build(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := bd.Build(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
