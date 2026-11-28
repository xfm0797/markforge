package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/markforge/markforge/internal/content"
)

func TestPostTemplateCRUDAndCreate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	// 内置模板可读，且带占位符
	builtin, err := a.GetPostTemplate("tutorial")
	if err != nil {
		t.Fatalf("读取内置模板失败: %v", err)
	}
	if !builtin.Builtin || !strings.Contains(builtin.Content, "{{title}}") {
		t.Errorf("内置模板内容异常: %+v", builtin)
	}

	// 保存自定义模板
	custom := "# {{title}}\n\n## 复盘\n\n- 做得好：\n- 待改进：\n"
	if err := a.SavePostTemplate("my-review", custom); err != nil {
		t.Fatalf("保存自定义模板失败: %v", err)
	}
	found := false
	for _, tpl := range a.PostTemplates() {
		if tpl.Name == "my-review" {
			found = true
			if tpl.Builtin {
				t.Error("自定义模板被标记为内置")
			}
			if tpl.Content != "" {
				t.Error("列表不应返回模板正文")
			}
		}
	}
	if !found {
		t.Fatal("模板列表缺少自定义模板")
	}

	// 套用模板新建文章：标题走 YAML，正文完成占位符替换
	rel, err := a.CreatePostWithTemplate("复盘: 一次发布", "post", false, "my-review")
	if err != nil {
		t.Fatalf("按模板新建文章失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	fm, body, err := content.SplitFrontMatter(data)
	if err != nil {
		t.Fatalf("front-matter 非法: %v\n%s", err, data)
	}
	parsed, err := content.ParseFrontMatter(fm)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Title != "复盘: 一次发布" {
		t.Errorf("标题丢失: %q", parsed.Title)
	}
	if !strings.Contains(string(body), "# 复盘: 一次发布") {
		t.Errorf("正文未替换 {{title}}:\n%s", body)
	}
	if !strings.Contains(string(body), "## 复盘") {
		t.Errorf("正文未套用自定义模板:\n%s", body)
	}

	// 删除自定义模板
	if err := a.DeletePostTemplate("my-review"); err != nil {
		t.Fatalf("删除自定义模板失败: %v", err)
	}
	if _, err := a.GetPostTemplate("my-review"); err == nil {
		t.Error("删除后仍能读取模板")
	}

	// 内置模板不可删除；非法名称/空内容被拒绝
	if err := a.DeletePostTemplate("blog"); err == nil {
		t.Error("内置模板不应允许删除")
	}
	if err := a.SavePostTemplate("../evil", "x"); err == nil {
		t.Error("非法模板名未被拒绝")
	}
	if err := a.SavePostTemplate("ok-name", "   "); err == nil {
		t.Error("空模板内容未被拒绝")
	}
}

func TestCreatePostWithMissingTemplate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.CreatePostWithTemplate("标题", "post", false, "not-exist"); err == nil {
		t.Fatal("不存在的模板未被拒绝")
	}
}
