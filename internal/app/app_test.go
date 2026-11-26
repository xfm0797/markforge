package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/content"
	"github.com/markforge/markforge/internal/testsupport"
)

// TestCreatePostWithYAMLTrickyTitle 标题里的 ": "、"#"、引号不能破坏 front-matter。
// 早期实现用字符串拼接生成 YAML，像「Redis 入门: 从零开始」这种中文常见标题
// 会直接产出非法 YAML，文章从此读不出来（列表里静默消失）。
func TestCreatePostWithYAMLTrickyTitle(t *testing.T) {
	titles := []string{
		"Redis 入门: 从零开始",
		"标题带 # 井号",
		`引号 "与 ' 单引号`,
		"- 以短横线开头",
		"[方括号] 开头",
	}
	for _, title := range titles {
		root := filepath.Join(t.TempDir(), "blog")
		a, err := Create(root, nil)
		if err != nil {
			t.Fatalf("创建项目失败: %v", err)
		}
		rel, err := a.CreatePost(title, "post", true)
		if err != nil {
			t.Fatalf("创建文章失败(%s): %v", title, err)
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		fm, _, err := content.SplitFrontMatter(data)
		if err != nil {
			t.Fatalf("标题 %q 生成的前置元数据非法: %v\n%s", title, err, data)
		}
		parsed, err := content.ParseFrontMatter(fm)
		if err != nil {
			t.Fatalf("标题 %q 解析失败: %v\n%s", title, err, data)
		}
		if parsed.Title != title {
			t.Errorf("标题丢失: 期望 %q，实际 %q", title, parsed.Title)
		}

		// 且必须能被内容加载器读到（端到端确认）
		all, err := content.LoadDir(root, "content")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range all {
			if strings.Contains(p.Title, "Redis") || p.Title == title {
				found = true
			}
		}
		if !found {
			t.Errorf("新建的文章未被加载: %q", parsed.Title)
		}
	}
}

// TestCreatePostDraftFlag 草稿标记必须写入 front-matter。
func TestCreatePostDraftFlag(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := a.CreatePost("草稿文章", "post", true)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, rel))
	fm, _, err := content.SplitFrontMatter(data)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := content.ParseFrontMatter(fm)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Draft {
		t.Error("draft 标记丢失")
	}
}

func TestOpenDiscoversExternalPlugin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	created, err := Create(root, nil)
	if err != nil {
		t.Fatalf("创建项目失败: %v", err)
	}
	created.Close()

	pluginDir := filepath.Join(root, "plugins", "dummy")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name: dummy\ncommand: [not-executed]\n"
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	a, err := Open(root, nil)
	if err != nil {
		t.Fatalf("打开项目失败: %v", err)
	}
	defer a.Close()
	for _, item := range a.Plugins() {
		if item["name"] != "dummy" {
			continue
		}
		if item["builtin"] != false {
			t.Errorf("进程外插件被标记为内置: %+v", item)
		}
		if item["enabled"] != false {
			t.Errorf("进程外插件未显式启用时不应执行: %+v", item)
		}
		return
	}
	t.Fatal("Open 未发现项目中的进程外插件")
}

func TestStartPreviewDraftsBuildsOnce(t *testing.T) {
	root := testsupport.ExampleSite(t)
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server.Port = 0
	cfg.Server.OpenBrowser = false
	a := newApp(root, cfg, nil)
	defer a.Close()

	start := func(drafts bool) {
		t.Helper()
		if _, err := a.StartPreview(drafts); err != nil {
			t.Fatalf("启动预览(drafts=%v)失败: %v", drafts, err)
		}
	}
	assertState := func(wantDrafts bool, wantReloads, wantPosts int) {
		t.Helper()
		st := a.serverStatus()
		if st == nil || !st.Running || st.Drafts != wantDrafts {
			t.Fatalf("预览状态异常: %+v", st)
		}
		if st.ReloadCount != wantReloads {
			t.Errorf("构建次数应为 %d，实际 %d", wantReloads, st.ReloadCount)
		}
		if st.LastBuild == nil || st.LastBuild.Posts != wantPosts {
			t.Errorf("文章数应为 %d，实际 %+v", wantPosts, st.LastBuild)
		}
	}

	start(true)
	assertState(true, 1, 5)
	start(true)
	assertState(true, 1, 5)
	start(false)
	assertState(false, 2, 4)
	start(true)
	assertState(true, 3, 5)
	a.StopPreview()
	start(false)
	assertState(false, 4, 4)
}
