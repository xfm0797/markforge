package content

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitFrontMatter(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantFM   string
		wantBody string
	}{
		{"标准", "---\ntitle: a\n---\n\n正文\n", "title: a\n", "正文\n"},
		{"无 front-matter", "正文开始\n# 标题\n", "", "正文开始\n# 标题\n"},
		{"CRLF", "---\r\ntitle: a\r\n---\r\n\r\nbody\r\n", "title: a\r\n", "body\r\n"},
		{"BOM", "\uFEFF---\ntitle: a\n---\n\nbody", "title: a\n", "body"},
		{"未闭合", "---\ntitle: a\n\nbody", "", "---\ntitle: a\n\nbody"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fm, body, err := SplitFrontMatter([]byte(c.input))
			if c.wantFM == "" && c.name == "未闭合" {
				if err == nil {
					t.Fatal("未闭合应报错")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(fm) != c.wantFM {
				t.Errorf("fm = %q, want %q", fm, c.wantFM)
			}
			if string(body) != c.wantBody {
				t.Errorf("body = %q, want %q", body, c.wantBody)
			}
		})
	}
}

func TestParseFrontMatterNormalizes(t *testing.T) {
	fm, err := ParseFrontMatter([]byte(`
title: 你好
date: 2026-01-02 10:00:00
tags: 技术, 随笔
categories: [工程, Go]
draft: true
weight: 3
unknown-key: keep-me
`))
	if err != nil {
		t.Fatal(err)
	}
	if fm.Title != "你好" {
		t.Errorf("title: %q", fm.Title)
	}
	if len(fm.Tags) != 2 || fm.Tags[0] != "技术" {
		t.Errorf("逗号分隔 tags 未规范化: %v", fm.Tags)
	}
	if len(fm.Categories) != 2 {
		t.Errorf("数组 categories: %v", fm.Categories)
	}
	if !fm.Draft || fm.Weight != 3 {
		t.Errorf("draft=%v weight=%d", fm.Draft, fm.Weight)
	}
	if fm.Extra["unknown-key"] != "keep-me" {
		t.Errorf("未知键应进入 Extra: %v", fm.Extra)
	}
}

func TestLoadDirAndPermalink(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "content", "posts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-03-05-hello.md"),
		[]byte("---\ntitle: Hello 世界\nslug: hi-there\ndate: 2026-03-05 08:00:00\ntags: [t1]\n---\n\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	posts, err := LoadDir(root, "content")
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 {
		t.Fatalf("文章数: %d", len(posts))
	}
	p := posts[0]
	if p.Title != "Hello 世界" {
		t.Errorf("title: %q", p.Title)
	}
	if p.EffectiveSlug() != "hi-there" {
		t.Errorf("slug: %q", p.EffectiveSlug())
	}
	u := Permalink(p, "/:year/:month/:slug/")
	if !strings.HasPrefix(u, "/2026/03/hi-there/") {
		t.Errorf("permalink: %q", u)
	}
	if p.WordCount == 0 || p.ReadMinutes < 1 {
		t.Errorf("字数统计异常: %d", p.WordCount)
	}
}

func TestBuildTOC(t *testing.T) {
	headings := []*Heading{
		{Level: 2, ID: "a", Text: "A"},
		{Level: 3, ID: "a1", Text: "A1"},
		{Level: 2, ID: "b", Text: "B"},
	}
	tree := BuildTOC(headings, 2, 6)
	if len(tree) != 2 {
		t.Fatalf("根节点数: %d", len(tree))
	}
	if len(tree[0].Children) != 1 || tree[0].Children[0].ID != "a1" {
		t.Errorf("子节点: %+v", tree[0].Children)
	}
}

func TestCountWords(t *testing.T) {
	n := CountWords("Hello 世界，你好呀 world")
	if n != 7 { // Hello=1 world=1 CJK=5
		t.Errorf("字数: %d", n)
	}
}
