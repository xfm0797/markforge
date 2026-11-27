package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	hexo := t.TempDir()
	write(t, filepath.Join(hexo, "source", "_posts", "a.md"), "x")
	if k, ok := Detect(hexo); !ok || k != "hexo" {
		t.Fatalf("应识别为 hexo，实际 %q %v", k, ok)
	}
	hugo := t.TempDir()
	write(t, filepath.Join(hugo, "content", "a.md"), "x")
	if k, ok := Detect(hugo); !ok || k != "hugo" {
		t.Fatalf("应识别为 hugo，实际 %q %v", k, ok)
	}
	if _, ok := Detect(t.TempDir()); ok {
		t.Fatal("空目录不应被识别")
	}
}

func TestImportHexo(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "source", "_posts", "hello.md"), "---\ntitle: Hello\n---\n\n正文\n")
	write(t, filepath.Join(src, "source", "_posts", "sub", "second.md"), "---\ntitle: Second\n---\n\n第二篇\n")
	write(t, filepath.Join(src, "source", "_drafts", "draft.md"), "---\ntitle: Draft\n---\n\n草稿\n")
	write(t, filepath.Join(src, "source", "images", "a.png"), "png-bytes")

	dst := t.TempDir()
	rep, err := Run(Options{Source: src, Root: dst, ContentDir: "content", StaticDir: "static", Kind: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Kind != "hexo" {
		t.Errorf("kind = %q", rep.Kind)
	}
	if rep.Imported != 2 {
		t.Errorf("应导入 2 篇，实际 %d（warnings: %v）", rep.Imported, rep.Warnings)
	}
	if rep.Assets != 1 {
		t.Errorf("应复制 1 个资源，实际 %d", rep.Assets)
	}
	for _, rel := range []string{"content/posts/hello.md", "content/posts/sub/second.md", "static/images/a.png"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			t.Errorf("目标缺失 %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "content", "posts", "draft.md")); !os.IsNotExist(err) {
		t.Error("_drafts 不应被导入")
	}
}

func TestImportHugoSections(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "content", "posts", "a.md"), "---\ntitle: A\n---\n\nA\n")
	write(t, filepath.Join(src, "content", "about.md"), "---\ntitle: About\n---\n\nAbout\n")
	write(t, filepath.Join(src, "content", "_index.md"), "---\ntitle: Home\n---\n\nHome\n")
	write(t, filepath.Join(src, "static", "css", "x.css"), "body{}")

	dst := t.TempDir()
	rep, err := Run(Options{Source: src, Root: dst, ContentDir: "content", StaticDir: "static", Kind: "hugo"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Imported != 2 {
		t.Errorf("应导入 2 篇，实际 %d（warnings: %v）", rep.Imported, rep.Warnings)
	}
	want := []string{"content/posts/a.md", "content/pages/about.md", "static/css/x.css"}
	for _, rel := range want {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(rel))); err != nil {
			t.Errorf("目标缺失 %s: %v", rel, err)
		}
	}
	if rep.Skipped != 1 {
		t.Errorf("_index.md 应被跳过，skipped=%d", rep.Skipped)
	}
}

func TestImportSkipsExistingAndTOML(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "source", "_posts", "keep.md"), "---\ntitle: 新\n---\n\n新内容\n")
	write(t, filepath.Join(src, "source", "_posts", "toml.md"), "+++\ntitle = \"T\"\n+++\n\n正文\n")

	dst := t.TempDir()
	existing := filepath.Join(dst, "content", "posts", "keep.md")
	write(t, existing, "---\ntitle: 旧\n---\n\n旧内容\n")

	rep, err := Run(Options{Source: src, Root: dst, ContentDir: "content", StaticDir: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Imported != 0 {
		t.Errorf("不应导入任何文件，实际 %d", rep.Imported)
	}
	if rep.Skipped != 2 {
		t.Errorf("应跳过 2 个，实际 %d", rep.Skipped)
	}
	data, _ := os.ReadFile(existing)
	if !strings.Contains(string(data), "旧内容") {
		t.Error("已存在的文件被覆盖")
	}
	if _, err := os.Stat(filepath.Join(dst, "content", "posts", "toml.md")); !os.IsNotExist(err) {
		t.Error("TOML front-matter 文件不应落盘")
	}
}

func TestImportDryRun(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "source", "_posts", "a.md"), "---\ntitle: A\n---\n\nA\n")
	dst := t.TempDir()
	rep, err := Run(Options{Source: src, Root: dst, ContentDir: "content", StaticDir: "static", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Imported != 1 {
		t.Errorf("dry-run 也应报告 1 篇，实际 %d", rep.Imported)
	}
	if _, err := os.Stat(filepath.Join(dst, "content", "posts", "a.md")); !os.IsNotExist(err) {
		t.Error("dry-run 不应写文件")
	}
}
