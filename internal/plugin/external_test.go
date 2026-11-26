package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/markforge/markforge/internal/config"
	"github.com/markforge/markforge/internal/markdown"
)

// 测试进程外插件：用 Python 脚本实现短代码与 afterBuild 写文件。
// 环境中没有 python3 时跳过。
func TestExternalPlugin(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 不可用，跳过进程外插件测试")
	}
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "plugins", "py-echo")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/usr/bin/env python3
import json, sys
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    hook = req.get("hook", "")
    payload = req.get("payload") or {}
    out = {}
    if hook == "shortcode":
        name = payload.get("params", {}).get("name", "world")
        out = {"html": "<b>hello " + name + "</b>"}
    elif hook == "afterBuild":
        out = {"files": {"py-echo.txt": "written-by-plugin"}}
    resp = {"id": req.get("id"), "ok": True, "payload": out}
    sys.stdout.write(json.dumps(resp) + "\n")
    sys.stdout.flush()
`
	manifest := `name: py-echo
displayName: 测试插件
command: [python3, plugin.py]
shortcodes: [echo]
disabledByDefault: true
`
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.py"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	enabled := true
	cfg.Plugins = append(cfg.Plugins, config.PluginConfig{Name: "py-echo", Enabled: &enabled})

	reg := NewRegistry(nil)
	reg.SetConfig(cfg)
	warns := reg.LoadExternal(filepath.Join(dir, "plugins"), dir)
	if len(warns) != 0 {
		t.Fatalf("加载警告: %v", warns)
	}

	fn, ok := reg.LookupShortcode("echo")
	if !ok {
		t.Fatal("短代码 echo 未注册")
	}
	out, err := fn(&markdown.ShortcodeContext{
		Name:   "echo",
		Params: map[string]string{"name": "MarkForge"},
	})
	if err != nil {
		t.Fatalf("短代码调用失败: %v", err)
	}
	if !strings.Contains(string(out), "hello MarkForge") {
		t.Errorf("短代码输出异常: %s", out)
	}

	// afterBuild 写文件
	written := map[string][]byte{}
	err = reg.AfterBuild(&BuildContext{
		Config:    cfg,
		OutputDir: dir,
		WriteFile: func(rel string, data []byte) error {
			written[rel] = data
			return nil
		},
	})
	if err != nil {
		t.Fatalf("afterBuild 失败: %v", err)
	}
	if string(written["py-echo.txt"]) != "written-by-plugin" {
		t.Errorf("插件写文件失败: %v", written)
	}

	// 未显式启用时应保持关闭
	cfg2 := config.Default()
	reg2 := NewRegistry(nil)
	reg2.SetConfig(cfg2)
	reg2.LoadExternal(filepath.Join(dir, "plugins"), dir)
	if _, ok := reg2.Enabled("py-echo"); ok {
		t.Error("未配置启用的进程外插件不应默认开启")
	}

	reg.Close()
}

func TestExternalPluginRequiresExplicitEnable(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "plugins", "dummy")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name: dummy\ncommand: [not-executed]\n"
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	reg := NewRegistry(nil)
	defer reg.Close()
	reg.SetConfig(cfg)
	if warns := reg.LoadExternal(filepath.Join(dir, "plugins"), dir); len(warns) != 0 {
		t.Fatalf("加载警告: %v", warns)
	}
	if _, enabled := reg.Enabled("dummy"); enabled {
		t.Fatal("manifest 省略 disabledByDefault 时，进程外插件仍应默认关闭")
	}

	enabled := true
	cfg.Plugins = append(cfg.Plugins, config.PluginConfig{Name: "dummy", Enabled: &enabled})
	reg.SetConfig(cfg)
	if _, enabled := reg.Enabled("dummy"); !enabled {
		t.Fatal("显式 enabled: true 后进程外插件应启用")
	}
}
