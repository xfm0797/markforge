package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/plugin"
	"github.com/markforge/markforge/internal/testsupport"
	"github.com/markforge/markforge/internal/theme"
)

// testBuilder 在临时副本上构造 Builder：示例站点会被 server 包的测试同时使用，
// 共用同一目录会让两个包的构建互相删文件（见 testsupport 包注释）。
func testBuilder(t *testing.T) (*Builder, string) {
	t.Helper()
	root := testsupport.ExampleSite(t)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	reg := plugin.NewRegistry(nil)
	reg.SetConfig(cfg)
	loader := &theme.Loader{Dir: testsupport.ThemesDir(t)}
	return New(root, cfg, reg, loader), root
}

func TestBuildExampleSite(t *testing.T) {
	b, root := testBuilder(t)
	out := filepath.Join(root, "dist")
	_ = os.RemoveAll(out)

	res, err := b.Build(context.Background())
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	if res.Posts != 4 {
		t.Errorf("发布文章数应为 4（草稿被排除），实际 %d", res.Posts)
	}

	mustContain(t, filepath.Join(out, "index.html"), "纸上集", "post-card")
	mustContain(t, filepath.Join(out, "about", "index.html"), "关于我")
	mustContain(t, filepath.Join(out, "archives", "index.html"), "归档")
	mustContain(t, filepath.Join(out, "sitemap.xml"), "<urlset")
	mustContain(t, filepath.Join(out, "rss.xml"), "<rss")
	mustContain(t, filepath.Join(out, "404.html"), "404")
	mustContain(t, filepath.Join(out, "assets", "css", "style.css"), "--accent")
	mustContain(t, filepath.Join(out, "uploads", "logo.svg"), "<svg")

	// 草稿不应产生页面
	if _, err := os.Stat(filepath.Join(out, "2026", "11", "draft-slow-writing")); err == nil {
		t.Error("草稿被错误地写入了生产构建产物")
	}

	// 文章页应包含目录、代码高亮、公式
	post := filepath.Join(out, "2026", "10", "markdown-guide", "index.html")
	mustContain(t, post, `class="toc"`, "math-display", `class="chroma"`, "footnotes", `class="notice notice-tip"`)

	// 二次构建应命中缓存
	res2, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res2.CacheHits == 0 {
		t.Error("二次构建未命中 Markdown 缓存")
	}
}

func TestDraftBuild(t *testing.T) {
	b, root := testBuilder(t)
	b.Cfg.Build.Drafts = true
	b.Cfg.Server.DraftMode = true
	res, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Posts != 5 {
		t.Errorf("草稿模式应包含 5 篇文章，实际 %d", res.Posts)
	}
	mustContain(t, filepath.Join(root, "dist", "2026", "11", "draft-slow-writing", "index.html"), "草稿预览模式")
}

func mustContain(t *testing.T, path string, wants ...string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	s := string(data)
	for _, w := range wants {
		if !strings.Contains(s, w) {
			t.Errorf("%s 缺少 %q", path, w)
		}
	}
}

// TestIncrementalKeepsMTimeAndPrunesStale 验证两条增量语义：
//  1. 内容未变的产物不被重写（mtime 不变），否则热重载会白白刷新浏览器缓存；
//  2. 已删除文章对应的旧产物会被清理，不会残留可访问的死链。
func TestIncrementalKeepsMTimeAndPrunesStale(t *testing.T) {
	b, root := testBuilder(t)
	out := filepath.Join(root, "dist")
	_ = os.RemoveAll(out)

	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(out, "index.html")
	before, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	// 制造一个"陈旧产物"
	stale := filepath.Join(out, "2020", "01", "old-post", "index.html")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	time.Sleep(10 * time.Millisecond)
	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("内容未变的页面被重写，增量写入失效")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("陈旧产物未被清理")
	}
}

// TestFuturePostExcluded 未来日期的文章默认不应出现在构建结果里。
func TestFuturePostExcluded(t *testing.T) {
	proj := testsupport.ExampleSite(t)
	// 明天的文章
	future := filepath.Join(proj, "content", "posts", "future.md")
	date := time.Now().Add(24 * time.Hour).Format("2006-01-02 15:04:05")
	body := "---\ntitle: 未来文章\ndate: " + date + "\n---\n\n正文\n"
	if err := os.WriteFile(future, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(proj)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Build.Future = false // 示例站点默认允许未来文章，这里显式关掉
	reg := plugin.NewRegistry(nil)
	reg.SetConfig(cfg)
	bd := New(proj, cfg, reg, &theme.Loader{Dir: testsupport.ThemesDir(t)})
	res, err := bd.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Posts != 4 {
		t.Errorf("未来文章不应参与构建，期望 4 篇，实际 %d", res.Posts)
	}
}

func TestAliasLifecycle(t *testing.T) {
	b, root := testBuilder(t)
	postPath := filepath.Join(root, "content", "posts", "hello-markforge.md")
	original, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatal(err)
	}
	withAlias := strings.Replace(string(original), "title:", "aliases: [/legacy/hello/]\ntitle:", 1)
	if withAlias == string(original) {
		t.Fatal("未能插入别名配置")
	}
	if err := os.WriteFile(postPath, []byte(withAlias), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	const aliasRel = "legacy/hello/index.html"
	mustContain(t, filepath.Join(root, "dist", filepath.FromSlash(aliasRel)), "canonical")
	if b.renderCache == nil || b.renderCache.Pages[aliasRel] == "" {
		t.Fatal("别名未进入页面渲染缓存")
	}

	res, err := b.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != len(b.renderCache.Pages) {
		t.Fatalf("稳定构建应复用全部缓存页面（含别名），复用 %d / %d", res.Skipped, len(b.renderCache.Pages))
	}

	if err := os.WriteFile(postPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", filepath.FromSlash(aliasRel))); !os.IsNotExist(err) {
		t.Error("删除别名配置后，旧跳转页仍残留")
	}
	if _, ok := b.renderCache.Pages[aliasRel]; ok {
		t.Error("删除别名配置后，缓存仍保留旧别名")
	}
}

func TestBuildRejectsEscapingAlias(t *testing.T) {
	b, root := testBuilder(t)
	postPath := filepath.Join(root, "content", "posts", "hello-markforge.md")
	original, err := os.ReadFile(postPath)
	if err != nil {
		t.Fatal(err)
	}
	withAlias := strings.Replace(string(original), "title:", "aliases: [../../escape]\ntitle:", 1)
	if err := os.WriteFile(postPath, []byte(withAlias), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = b.Build(context.Background())
	if err == nil || !strings.Contains(err.Error(), "输出路径") {
		t.Fatalf("逃逸别名应被输出路径校验拒绝，实际错误: %v", err)
	}
	outside := filepath.Clean(filepath.Join(root, "dist", "..", "..", "escape", "index.html"))
	if _, statErr := os.Stat(outside); !os.IsNotExist(statErr) {
		t.Fatalf("逃逸别名写出了输出目录: %s", outside)
	}
}

func TestExtrasLifecycleAndCachePersistence(t *testing.T) {
	b, root := testBuilder(t)
	extras := []string{"/nested/old.txt", "uploads/logo.svg"}
	b.Reg.Register(&plugin.Descriptor{
		Name: "test-extras",
		AfterBuild: func(ctx *plugin.BuildContext) error {
			for _, rel := range extras {
				if err := ctx.WriteFile(rel, []byte(rel)); err != nil {
					return err
				}
			}
			return nil
		},
	})
	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}

	extras = []string{"nested/new.txt"}
	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "nested", "old.txt")); !os.IsNotExist(err) {
		t.Error("上一轮 extras 未在新一轮成功后删除")
	}
	mustContain(t, filepath.Join(root, "dist", "nested", "new.txt"), "nested/new.txt")
	// logo.svg 上一轮被 extras 占用，本轮已由普通静态资源接管，不能误删。
	mustContain(t, filepath.Join(root, "dist", "uploads", "logo.svg"), "<svg")

	rc := loadRenderCache(filepath.Join(root, ".markforge", "render-cache.json"))
	want := []string{"nested/new.txt", "rss.xml", "sitemap.xml"}
	if !slices.Equal(rc.Extras, want) {
		t.Fatalf("extras 变化未持久化，实际 %v，期望 %v", rc.Extras, want)
	}
}

func TestAfterBuildFailurePreservesPreviousExtras(t *testing.T) {
	b, root := testBuilder(t)
	fail := false
	b.Reg.Register(&plugin.Descriptor{
		Name: "test-after-build-failure",
		AfterBuild: func(ctx *plugin.BuildContext) error {
			if fail {
				return errors.New("模拟 afterBuild 失败")
			}
			return ctx.WriteFile("keep.txt", []byte("keep"))
		},
	})
	if _, err := b.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	previousCache := b.renderCache

	// 删除文章会强制走完整 prune；旧 extras 仍须保留到 afterBuild 成功。
	if err := os.Remove(filepath.Join(root, "content", "posts", "hello-markforge.md")); err != nil {
		t.Fatal(err)
	}
	fail = true
	if _, err := b.Build(context.Background()); err == nil {
		t.Fatal("预期 afterBuild 返回错误")
	}
	for _, rel := range []string{"keep.txt", "rss.xml", "sitemap.xml"} {
		if _, err := os.Stat(filepath.Join(root, "dist", rel)); err != nil {
			t.Errorf("失败构建删除了上一轮产物 %s: %v", rel, err)
		}
	}
	if b.renderCache != previousCache {
		t.Error("失败构建不应推进内存中的页面缓存")
	}
}
