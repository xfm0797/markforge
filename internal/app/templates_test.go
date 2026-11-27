package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
)

func TestCreatePostWithBuiltinTemplate(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePostWithTemplate("Redis 入门: 从零开始", "post", true, "tutorial")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)

	if !strings.HasPrefix(body, "---\n") {
		t.Fatalf("缺少自动生成的 front-matter:\n%s", body)
	}
	// 标题里的冒号不能让 front-matter 失效
	fm, _, err := content.SplitFrontMatter(data)
	if err != nil {
		t.Fatalf("front-matter 非法: %v\n%s", err, body)
	}
	parsed, err := content.ParseFrontMatter(fm)
	if err != nil {
		t.Fatalf("front-matter 解析失败: %v", err)
	}
	if parsed.Title != "Redis 入门: 从零开始" {
		t.Errorf("标题丢失: %q", parsed.Title)
	}
	if !parsed.Draft {
		t.Error("draft 标记未写入")
	}
	if !strings.Contains(body, "# Redis 入门: 从零开始") {
		t.Errorf("模板正文未渲染标题:\n%s", body)
	}
	if !strings.Contains(body, "## 步骤") {
		t.Errorf("未使用教程模板骨架:\n%s", body)
	}
}

func TestProjectPostTemplateOverridesBuiltin(t *testing.T) {
	a, root := newTestApp(t)
	dir := postTemplateDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	custom := "# {{title}}\n\n本周（{{year}}-{{month}}-{{day}}）的进展。\n"
	if err := os.WriteFile(filepath.Join(dir, "weekly.md"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	list := a.PostTemplates()
	var found bool
	for _, tpl := range list {
		if tpl.Name == "weekly" {
			found = true
			if tpl.Builtin {
				t.Error("项目模板不应标记为内置")
			}
			if tpl.Label != "{{title}}" && tpl.Label != "weekly" {
				// 首行是占位符标题，展示名可能保留占位符
				t.Logf("模板展示名: %q", tpl.Label)
			}
		}
	}
	if !found {
		t.Fatal("PostTemplates 未包含项目模板 weekly")
	}

	rel, err := a.CreatePostWithTemplate("第 40 周", "post", false, "weekly")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, rel))
	body := string(data)
	now := time.Now()
	if !strings.Contains(body, "本周（"+now.Format("2006-01-02")+"）的进展。") {
		t.Errorf("占位符未替换:\n%s", body)
	}
	if !strings.Contains(body, "# 第 40 周") {
		t.Errorf("标题占位符未替换:\n%s", body)
	}
}

func TestCreatePostUnknownTemplate(t *testing.T) {
	a, _ := newTestApp(t)
	if _, err := a.CreatePostWithTemplate("标题", "post", false, "no-such-template"); err == nil {
		t.Fatal("未知模板应返回错误")
	}
}

func TestCreateWithSiteTemplate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "docs")
	a, err := CreateWithOptions(root, nil, SiteOptions{Title: "产品文档", Template: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := a.Config()
	if cfg.Site.Title != "产品文档" {
		t.Errorf("站点标题未生效: %q", cfg.Site.Title)
	}
	if cfg.Theme.Name != "minimal" {
		t.Errorf("文档模板应使用 minimal 主题，实际 %q", cfg.Theme.Name)
	}
	if enabled, ok := pluginEnabled(cfg, "rss"); !ok || enabled {
		t.Errorf("文档模板应禁用 rss（存在=%v, 启用=%v）", ok, enabled)
	}
	var hasGuide bool
	for _, m := range cfg.Menus {
		if m.Name == "指南" {
			hasGuide = true
		}
	}
	if !hasGuide {
		t.Errorf("文档模板缺少「指南」菜单: %+v", cfg.Menus)
	}
	if _, err := os.Stat(filepath.Join(root, "content", "posts", "quickstart.md")); err != nil {
		t.Errorf("缺少示例文章 quickstart.md: %v", err)
	}

	// 显式主题覆盖模板默认主题
	root2 := filepath.Join(t.TempDir(), "blog")
	a2, err := CreateWithOptions(root2, nil, SiteOptions{Template: "docs", Theme: "paper"})
	if err != nil {
		t.Fatal(err)
	}
	if a2.Config().Theme.Name != "paper" {
		t.Errorf("显式主题应覆盖模板，实际 %q", a2.Config().Theme.Name)
	}

	// 未知模板
	if _, err := CreateWithOptions(filepath.Join(t.TempDir(), "x"), nil, SiteOptions{Template: "nope"}); err == nil {
		t.Fatal("未知站点模板应返回错误")
	}
}

func TestPluginPresets(t *testing.T) {
	a, _ := newTestApp(t)

	if err := a.SetPluginEnabled("rss", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SavePluginPreset("精简"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPluginEnabled("rss", true); err != nil {
		t.Fatal(err)
	}

	list, err := a.PluginPresets()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "精简" {
		t.Fatalf("预设未保存: %+v", list)
	}

	if _, err := a.ApplyPluginPreset("精简"); err != nil {
		t.Fatal(err)
	}
	if enabled, ok := pluginEnabled(a.Config(), "rss"); !ok || enabled {
		t.Errorf("应用预设后 rss 应禁用（存在=%v, 启用=%v）", ok, enabled)
	}

	if _, err := a.ApplyPluginPreset("不存在"); err == nil {
		t.Fatal("应用不存在的预设应报错")
	}
	if _, err := a.SavePluginPreset("  "); err == nil {
		t.Fatal("空名称应报错")
	}

	list, err = a.DeletePluginPreset("精简")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("删除后应为空: %+v", list)
	}
}

func pluginEnabled(cfg *config.Config, name string) (enabled bool, found bool) {
	for _, p := range cfg.Plugins {
		if p.Name == name {
			return p.IsEnabled(), true
		}
	}
	return false, false
}
