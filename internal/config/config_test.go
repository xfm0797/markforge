package config

import "testing"

// TestParseBoolDefaults 布尔项缺省时必须取默认值 true，
// 而不是 Go 零值 false——否则精简过的 config.yaml 会静默关掉
// 语法高亮、增量构建与热重载。
func TestParseBoolDefaults(t *testing.T) {
	cfg, err := Parse([]byte("site:\n  title: t\nbuild:\n  permalink: /:slug/\nserver:\n  port: 4000\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Build.Highlight {
		t.Error("build.highlight 缺省应为 true")
	}
	if !cfg.Build.Incremental {
		t.Error("build.incremental 缺省应为 true")
	}
	if !cfg.Build.CleanOutput {
		t.Error("build.cleanOutput 缺省应为 true")
	}
	if !cfg.Server.LiveReload {
		t.Error("server.liveReload 缺省应为 true")
	}
	if !cfg.Server.OpenBrowser {
		t.Error("server.openBrowser 缺省应为 true")
	}
}

// TestParseExplicitFalse 显式写出的 false 不能被默认值覆盖。
func TestParseExplicitFalse(t *testing.T) {
	cfg, err := Parse([]byte(`site:
  title: t
build:
  permalink: /:slug/
  highlight: false
  incremental: false
server:
  port: 4000
  liveReload: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Build.Highlight {
		t.Error("显式 highlight: false 被默认值覆盖")
	}
	if cfg.Build.Incremental {
		t.Error("显式 incremental: false 被默认值覆盖")
	}
	if cfg.Server.LiveReload {
		t.Error("显式 liveReload: false 被默认值覆盖")
	}
}
