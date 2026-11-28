package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThemeFilesListReadSave(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	files, err := a.ThemeFiles("paper")
	if err != nil {
		t.Fatalf("列出主题文件失败: %v", err)
	}
	var hasManifest, hasIndex bool
	for _, f := range files {
		switch f.Path {
		case "theme.yaml":
			hasManifest = true
		case "layouts/index.html":
			hasIndex = true
		}
	}
	if !hasManifest || !hasIndex {
		t.Fatalf("文件列表缺少 theme.yaml 或 layouts/index.html: %+v", files)
	}

	got, err := a.ReadThemeFile("paper", "layouts/index.html")
	if err != nil {
		t.Fatalf("读取布局失败: %v", err)
	}
	if got.Builtin || got.ReadOnly {
		t.Error("项目主题不应标记为内置只读")
	}
	original := got.Content

	// 合法修改：应落盘并生成历史备份
	edited := original + "\n<!-- edited -->\n"
	if err := a.SaveThemeFile("paper", "layouts/index.html", edited); err != nil {
		t.Fatalf("保存合法模板失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "themes", "paper", "layouts", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<!-- edited -->") {
		t.Error("保存后的文件未包含修改内容")
	}
	history := filepath.Join(root, ".markforge", "theme-history", "paper")
	entries, err := os.ReadDir(history)
	if err != nil || len(entries) == 0 {
		t.Errorf("未生成主题历史备份: %v", err)
	}

	// 语法错误：应回滚，磁盘内容保持不变
	if err := a.SaveThemeFile("paper", "layouts/index.html", "{{ if }}"); err == nil {
		t.Fatal("非法模板语法未被拒绝")
	}
	data, _ = os.ReadFile(filepath.Join(root, "themes", "paper", "layouts", "index.html"))
	if !strings.Contains(string(data), "<!-- edited -->") {
		t.Error("校验失败后未回滚到保存前的内容")
	}

	// 路径穿越与非布局文件应被拒绝
	for _, p := range []string{"../evil.html", "assets/css/style.css", "layouts/../evil.html"} {
		if err := a.SaveThemeFile("paper", p, "x"); err == nil {
			t.Errorf("路径 %q 未被拒绝", p)
		}
	}
}

func TestThemeFilesBuiltinReadOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	got, err := a.ReadThemeFile("minimal", "theme.yaml")
	if err != nil {
		t.Fatalf("读取内置主题失败: %v", err)
	}
	if !got.Builtin || !got.ReadOnly {
		t.Error("内置主题应为只读")
	}
	if err := a.SaveThemeFile("minimal", "theme.yaml", got.Content); err == nil {
		t.Fatal("内置主题不应允许写入")
	}
}
