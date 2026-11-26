package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/theme"
)

// genScaleSite 生成接近真实的万篇站点：
// 每篇 1~2KB 正文（标题层级/列表/代码块/表格/引用/公式），2~4 个标签、
// 1 个分类，其中标题、摘要、日期各不相同——同质化过高的数据会让缓存
// 命中率虚高，测不出真实开销。
func genScaleSite(tb testing.TB, n int) string {
	tb.Helper()
	root := tb.TempDir()
	dirs := []string{"content/posts", "content/pages", "static/uploads", "static/images"}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Site.Title = "万篇基准站"
	cfg.Site.BaseURL = "https://example.com"
	cfg.Build.Paginate = 10
	cfg.Build.Parallel = 0 // 用满核
	if err := cfg.Save(root); err != nil {
		tb.Fatal(err)
	}

	start := time.Date(2018, 1, 1, 8, 0, 0, 0, time.Local)
	cats := []string{"工程实践", "性能优化", "架构设计", "工具链", "读书笔记", "运维"}
	tagPool := make([]string, 40)
	for i := range tagPool {
		tagPool[i] = fmt.Sprintf("标签%d", i)
	}

	for i := 0; i < n; i++ {
		tags := []string{tagPool[i%len(tagPool)], tagPool[(i*7+3)%len(tagPool)]}
		if i%5 == 0 {
			tags = append(tags, "精选")
		}
		fm := fmt.Sprintf(
			"---\ntitle: 第 %d 篇：%s 的实践记录\ndate: %s\ntags: [%s]\ncategories: [%s]\ndescription: 这是第 %d 篇文章的摘要，用于验证摘要渲染与列表页开销。\n---\n\n",
			i, cats[i%len(cats)], start.Add(time.Duration(i)*37*time.Minute).Format("2006-01-02 15:04:05"),
			strings.Join(tags, ", "), cats[i%len(cats)], i)
		body := fmt.Sprintf(`## 背景

第 %d 篇基准正文。真实的博客文章通常包含多个段落、列表、代码与表格，
这里用结构相近但内容不同的文本模拟，避免缓存把开销吃掉。

- 要点 %d-1：先测量再优化
- 要点 %d-2：关注 p95 而不是均值
- 要点 %d-3：增量构建的正确性优先于速度

### 数据

| 指标 | 数值 |
| --- | --- |
| 文章编号 | %d |
| 段落数 | 6 |

> 引用一段话，说明万篇规模下模板层的真实成本。

`+"```go"+`
func build%d() error {
    // 模拟代码高亮
    return nil
}
`+"```"+`

正文收尾段落，让每篇文章的渲染成本接近真实值。
`, i, i, i, i, i, i)
		p := filepath.Join(root, "content", "posts", fmt.Sprintf("%04d-post.md", i))
		if err := os.WriteFile(p, []byte(fm+body), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	// 几个独立页面
	for _, name := range []string{"about", "links", "uses"} {
		p := filepath.Join(root, "content", "pages", name+".md")
		body := fmt.Sprintf("---\ntitle: %s\n---\n\n这是 %s 页面。\n", name, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

func newScaleBuilder(tb testing.TB, root string) *Builder {
	tb.Helper()
	cfg, err := config.Load(root)
	if err != nil {
		tb.Fatal(err)
	}
	reg := plugin.NewRegistry(nil)
	reg.SetConfig(cfg)
	repoThemes, err := filepath.Abs("../../themes")
	if err != nil {
		tb.Fatal(err)
	}
	return New(root, cfg, reg, &theme.Loader{Dir: repoThemes})
}

// TestBuildScalePhases 打印万篇站点一次完整构建的各阶段耗时，
// 用于回答"模板层在真实规模下到底占多少"。
//
//	go test ./internal/build -run TestBuildScalePhases -v -timeout 20m
func TestBuildScalePhases(t *testing.T) {
	if testing.Short() {
		t.Skip("万篇站点构建较慢，-short 跳过")
	}
	const n = 10000
	root := genScaleSite(t, n)
	bd := newScaleBuilder(t, root)

	var phases []string
	last := time.Now()
	bd.WithProgress(func(p Progress) {
		now := time.Now()
		if p.Phase != "" {
			phases = append(phases, fmt.Sprintf("%-10s %8.1f ms  %s", p.Phase, float64(now.Sub(last))/1e6, p.Message))
		}
		last = now
	})

	start := time.Now()
	res, err := bd.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	total := time.Since(start)
	t.Logf("站点：%d 篇文章，%d 个页面，%d 个输出文件", res.Posts, res.Pages, res.Files)
	for _, p := range phases {
		t.Log("  " + p)
	}
	t.Logf("总计 %.2f s（%.0f 篇/秒，缓存命中 %d）", total.Seconds(), float64(res.Posts)/total.Seconds(), res.CacheHits)
	t.Logf("  阶段耗时(ms): %s", fmtPhases(res.Phases))

	// 第二次构建：Markdown 与页面层全命中
	phases = nil
	last = time.Now()
	start = time.Now()
	res2, err := bd.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("二次构建 %.2f s（Markdown 命中 %d/%d，页面渲染 %d / 复用 %d）",
		time.Since(start).Seconds(), res2.CacheHits, res2.Posts+res2.Pages, res2.Rendered, res2.Skipped)
	t.Logf("  阶段耗时(ms): %s", fmtPhases(res2.Phases))

	// 改一篇文章（模拟编辑保存触发热重载）
	p := filepath.Join(root, "content", "posts", "0042-post.md")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n\n追加一段。\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	res3, err := bd.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("改正文后 %.2f s（Markdown 命中 %d，输出 %d 文件，渲染 %d / 复用 %d）",
		time.Since(start).Seconds(), res3.CacheHits, res3.Files, res3.Rendered, res3.Skipped)
	t.Logf("  阶段耗时(ms): %s", fmtPhases(res3.Phases))

	// 只改标题（不动正文）：字数聚合值不变，首页那一千页应当全部命中。
	// 这一对照说明失效范围确实由"依赖边"决定，而不是靠运气。
	replaceIn(t, p, "第 42 篇：", "第 42 篇改名：")
	start = time.Now()
	res4, err := bd.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("只改标题 %.2f s（渲染 %d / 复用 %d）", time.Since(start).Seconds(), res4.Rendered, res4.Skipped)
	t.Logf("  阶段耗时(ms): %s", fmtPhases(res4.Phases))
}

func fmtPhases(m map[string]int64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%d ", k, m[k])
	}
	return b.String()
}

// BenchmarkBuild10k 衡量无改动重建的稳定开销（开发服务器热重载路径）。
func BenchmarkBuild10k(b *testing.B) {
	root := genScaleSite(b, 10000)
	bd := newScaleBuilder(b, root)
	if _, err := bd.Build(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := bd.Build(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}
