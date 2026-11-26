package theme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateDetectsMissingLayoutsAndBadSchema(t *testing.T) {
	dir := t.TempDir()
	must := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must("theme.yaml", `name: broken
displayName: Broken
config:
  - key: accent
    label: 主题色
    type: color
    default: "blue"
  - key: mode
    label: 模式
    type: select
  - key: n
    label: 数量
    type: number
    default: "abc"
  - key: accent
    label: 重复
    type: text
  - key: weird
    label: 未知类型
    type: rainbow
`)
	must("layouts/base.html", `{{define "base"}}<html>{{template "main" .}}</html>{{end}}`)
	must("layouts/index.html", `{{define "main"}}<link href="{{ asset "css/nope.css" }}">{{end}}{{template "base" .}}`)

	th, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	warns := strings.Join(th.Validate(), "\n")
	for _, want := range []string{
		"layouts/post.html",    // 缺少文章布局
		"layouts/archive.html", // 缺少归档布局
		"layouts/404.html",     // 缺少 404
		"不是合法颜色",               // color 默认值非法
		"select 但没有 options",   // select 无候选项
		"不是数字",                 // number 默认值非法
		`配置项 key "accent" 重复`,  // 重复 key
		`type "rainbow" 不受支持`,  // 未知类型
		"assets/css/nope.css",  // 引用了不存在的资源
	} {
		if !strings.Contains(warns, want) {
			t.Errorf("校验结果缺少 %q\n实际:\n%s", want, warns)
		}
	}
}

func TestValidateBuiltinThemesAreClean(t *testing.T) {
	loader := &Loader{Dir: "../../themes"}
	for _, name := range []string{"paper", "minimal"} {
		th, err := loader.Load(name)
		if err != nil {
			t.Fatalf("加载内置主题 %s 失败: %v", name, err)
		}
		if warns := th.Validate(); len(warns) > 0 {
			t.Errorf("内置主题 %s 不应有校验警告:\n%s", name, strings.Join(warns, "\n"))
		}
	}
}

func TestResolveLayoutStrict(t *testing.T) {
	th := &Theme{Name: "t", Layouts: map[string]string{"base": "", "index": ""}}
	if got := th.ResolveLayout("home", ""); got != "index" {
		t.Errorf("首页应解析到 index，实际 %q", got)
	}
	// 缺 post 布局时必须返回空字符串，不能兜底成 index
	if got := th.ResolveLayout("post", ""); got != "" {
		t.Errorf("缺少 post 布局时应返回空，实际 %q", got)
	}
	if err := th.RequireLayouts("post"); err == nil {
		t.Error("RequireLayouts 应报告缺失的 post 布局")
	}
	th.Layouts["single"] = ""
	if got := th.ResolveLayout("post", ""); got != "single" {
		t.Errorf("应回退到 single，实际 %q", got)
	}
	if err := th.RequireLayouts("post"); err != nil {
		t.Errorf("有 single 时不应报错: %v", err)
	}
}

func TestInstallCopiesTheme(t *testing.T) {
	dir := t.TempDir()
	loader := &Loader{Dir: "../../themes"}
	dest := filepath.Join(dir, "my-theme")
	if err := loader.Install("minimal", dest, "my-theme"); err != nil {
		t.Fatal(err)
	}

	th, err := LoadDir(dest)
	if err != nil {
		t.Fatalf("复制出的主题无法加载: %v", err)
	}
	if th.Name != "my-theme" || th.DisplayName != "my-theme" {
		t.Errorf("主题标识未改写: name=%q display=%q", th.Name, th.DisplayName)
	}
	if _, ok := th.Layouts["post"]; !ok {
		t.Error("布局未复制完整")
	}
	if len(th.AssetList) == 0 {
		t.Error("静态资源未复制")
	}
	if warns := th.Validate(); len(warns) > 0 {
		t.Errorf("复制出的主题应保持校验干净:\n%s", strings.Join(warns, "\n"))
	}

	// 目标已存在时拒绝，避免覆盖用户改动
	if err := loader.Install("minimal", dest, "my-theme"); err == nil {
		t.Error("目标目录已存在时应报错")
	}
	// 非法名称
	if err := loader.Install("minimal", filepath.Join(dir, "X"), "Bad Name"); err == nil {
		t.Error("非法主题名应报错")
	}
	// 不存在的来源
	if err := loader.Install("nope", filepath.Join(dir, "n2"), "n2"); err == nil {
		t.Error("来源主题不存在时应报错")
	}
}
