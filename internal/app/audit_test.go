package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSiteAuditReportsProblems(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	write := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 两篇文章使用相同的日期与 slug → 固定链接冲突。
	write("content/posts/dup-a.md", "---\ntitle: 重复 A\ndate: 2024-05-01\nslug: dup\ndescription: 描述\n---\n\n正文\n")
	write("content/posts/dup-b.md", "---\ntitle: 重复 B\ndate: 2024-05-01\nslug: dup\ndescription: 描述\n---\n\n正文\n")

	// 缺少标题（无 front-matter、无一级标题），且链接与图片均不存在。
	write("content/posts/no-title.md", "这里没有标题。\n\n[坏链](./missing.md) 和 ![缺图](/uploads/nope.png)\n")

	// 合法图片不应被误报。
	write("static/uploads/logo.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	write("content/posts/with-image.md", "---\ntitle: 有图\ndescription: 描述\n---\n\n![logo](/uploads/logo.svg)\n")

	res, err := a.SiteAudit()
	if err != nil {
		t.Fatal(err)
	}
	if res.Score >= 100 {
		t.Errorf("存在问题时分数应低于 100，实际 %d", res.Score)
	}

	codes := map[string]int{}
	for _, is := range res.Issues {
		codes[is.Code]++
	}
	for _, want := range []string{"duplicate-permalink", "missing-title", "broken-link", "missing-image"} {
		if codes[want] == 0 {
			t.Errorf("缺少 %s 问题，实际: %+v", want, codes)
		}
	}
	if codes["missing-image"] != 1 {
		t.Errorf("应只报告 1 个缺失图片，实际 %d", codes["missing-image"])
	}
	if res.Stats.ImagesChecked < 2 {
		t.Errorf("图片检查数异常：%d", res.Stats.ImagesChecked)
	}
	if res.Stats.Errors == 0 || res.Stats.Warnings == 0 {
		t.Errorf("统计异常：%+v", res.Stats)
	}
}

func TestSiteAuditHealthySiteScoresHigh(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	// 给示例的「关于」页补上描述，消除唯一的内容警告。
	about := filepath.Join(root, "content", "pages", "about.md")
	if err := os.WriteFile(about, []byte("---\ntitle: 关于\nlayout: page\ndescription: 关于本站\n---\n\n# 关于\n\n用一句话介绍你自己。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := a.SiteAudit()
	if err != nil {
		t.Fatal(err)
	}
	if res.Score != 100 {
		t.Errorf("干净站点应为 100 分，实际 %d，问题: %+v", res.Score, res.Issues)
	}
	if res.Stats.Posts == 0 || res.Stats.Pages == 0 {
		t.Errorf("统计异常：%+v", res.Stats)
	}
}
