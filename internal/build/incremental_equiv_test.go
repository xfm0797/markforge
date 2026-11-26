package build

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 增量构建的正确性证明：把"改了内容之后的增量重建"与"在全新目录里全量重建"
// 的产物逐字节比对。
//
// 这是页面级渲染缓存必须付出的一次测试成本。缓存是一张"输出路径 → 输入指纹"
// 的表，一旦某个页面该更新而我们判定它没变，用户看到的就是过期页面——
// 这类 bug 在开发期极难发现，上线后表现为"改了标题但首页还是旧的"。
// 因此正确性不靠推演，靠"增量结果 == 全量结果"这条等价性断言。
func TestIncrementalEquivalence(t *testing.T) {
	if testing.Short() {
		t.Skip("等价性测试需要多次全量构建，-short 跳过")
	}
	const n = 120
	root := genScaleSite(t, n)
	bd := newScaleBuilder(t, root)
	ctx := context.Background()

	for i := 0; i < 2; i++ { // 第一次建缓存，第二次确认稳定命中
		if _, err := bd.Build(ctx); err != nil {
			t.Fatalf("预热构建失败: %v", err)
		}
	}

	// 一次覆盖全部失效路径的变更集：
	// 正文（影响阅读时长与摘要）、标题、标签（影响标签页）、日期（影响排序与
	// 分页归属）、新增（影响首页与归档）、删除（影响清理与分页数量）。
	appendTo(t, filepath.Join(root, "content", "posts", "0010-post.md"), "\n\n追加一段，改变字数。\n")
	replaceIn(t, filepath.Join(root, "content", "posts", "0020-post.md"), "第 20 篇：架构设计 的实践记录", "第 20 篇：改过的标题")
	replaceIn(t, filepath.Join(root, "content", "posts", "0030-post.md"), "tags: [标签30, 标签13, 精选]", "tags: [全新标签]")
	replaceIn(t, filepath.Join(root, "content", "posts", "0050-post.md"), "date: 2018-01-02 14:50:00", "date: 2019-06-01 14:50:00")
	if err := os.Remove(filepath.Join(root, "content", "posts", "0040-post.md")); err != nil {
		t.Fatal(err)
	}
	newPost := filepath.Join(root, "content", "posts", "0120-new.md")
	if err := os.WriteFile(newPost, []byte("---\ntitle: 新加的一篇\ndate: 2026-03-01 10:00:00\ntags: [标签1]\ncategories: [工具链]\n---\n\n新内容。\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := bd.Build(ctx)
	if err != nil {
		t.Fatalf("增量构建失败: %v", err)
	}
	if res.Skipped == 0 {
		t.Fatal("增量构建没有复用任何页面，等于全量")
	}

	// 参照站点：同样的内容，全新目录、全新缓存、一次全量构建。
	ref := filepath.Join(t.TempDir(), "site")
	copySiteInputs(t, root, ref)
	rbd := newScaleBuilder(t, ref)
	if _, err := rbd.Build(ctx); err != nil {
		t.Fatalf("参照构建失败: %v", err)
	}

	compareTrees(t, filepath.Join(root, "dist"), filepath.Join(ref, "dist"), res)
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, []byte(s)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func replaceIn(t *testing.T, path, old, new string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s 中找不到 %q（用例前提被破坏）", path, old)
	}
	out := strings.Replace(string(data), old, new, 1)
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copySiteInputs 只复制"输入"（内容、静态资源、配置），不带 dist 与 .markforge，
// 保证参照构建是冷启动。
func copySiteInputs(t *testing.T, src, dst string) {
	t.Helper()
	for _, rel := range []string{"content", "static"} {
		walkCopy(t, filepath.Join(src, rel), filepath.Join(dst, rel))
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(src, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "config.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func walkCopy(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// volatileFiles 是天生带时间戳、不该参与逐字节比对的产物。
var volatileFiles = map[string]bool{
	".markforge-build.json": true, // generatedAt
	"rss.xml":               true, // lastBuildDate
	"atom.xml":              true,
}

func listFiles(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func compareTrees(t *testing.T, a, b string, res *Result) {
	t.Helper()
	filesA := listFiles(t, a)
	filesB := listFiles(t, b)

	for rel := range filesA {
		if _, ok := filesB[rel]; !ok {
			t.Errorf("增量产物多出文件 %s（陈旧产物未被清理）", rel)
		}
	}
	for rel := range filesB {
		if _, ok := filesA[rel]; !ok {
			t.Errorf("增量产物缺少文件 %s（页面未被渲染）", rel)
		}
	}
	htmlChecked := 0
	for rel := range filesA {
		if _, ok := filesB[rel]; !ok || volatileFiles[rel] {
			continue
		}
		if !strings.HasSuffix(rel, ".html") && !strings.HasSuffix(rel, ".xml") {
			continue
		}
		da, err := os.ReadFile(filepath.Join(a, rel))
		if err != nil {
			t.Fatal(err)
		}
		db, err := os.ReadFile(filepath.Join(b, rel))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(da, db) {
			t.Errorf("增量与全量产物不一致: %s（%d vs %d 字节）%s", rel, len(da), len(db), firstDiff(da, db))
		}
		if strings.HasSuffix(rel, ".html") {
			htmlChecked++
		}
	}
	if htmlChecked == 0 {
		t.Fatal("没有比对到任何 HTML 产物，用例失效")
	}
	t.Logf("等价性通过：比对 %d 个 HTML，增量渲染 %d / 复用 %d", htmlChecked, res.Rendered, res.Skipped)
}

// firstDiff 定位第一处不同，输出可比对的一小段上下文。
// 只说"不一致"的断言在排查时要重新跑一遍现场，不如当场给出证据。
func firstDiff(a, b []byte) string {
	la := strings.Split(string(a), "\n")
	lb := strings.Split(string(b), "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] != lb[i] {
			return "\n  增量: " + clip(la[i]) + "\n  全量: " + clip(lb[i])
		}
	}
	return "（行内容相同，差异在行尾或长度）"
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}
