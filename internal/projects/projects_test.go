package projects

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/markforge/markforge/internal/config"
)

func TestTouchAndLoadOrder(t *testing.T) {
	t.Setenv("MARKFORGE_HOME", t.TempDir())

	if err := Touch("/sites/one", "站点一"); err != nil {
		t.Fatal(err)
	}
	if err := Touch("/sites/two", "站点二"); err != nil {
		t.Fatal(err)
	}
	list, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("期望 2 条记录，实际 %d", len(list))
	}
	if list[0].Root != filepath.Clean("/sites/two") {
		t.Fatalf("最近打开的站点应排在最前，实际 %q", list[0].Root)
	}

	// 再次打开第一个站点：去重并置顶
	if err := Touch("/sites/one", "站点一"); err != nil {
		t.Fatal(err)
	}
	list, _ = Load()
	if len(list) != 2 {
		t.Fatalf("重复打开不应产生新记录，实际 %d 条", len(list))
	}
	if list[0].Root != filepath.Clean("/sites/one") {
		t.Fatalf("重新打开后应置顶，实际 %q", list[0].Root)
	}
}

func TestMostRecentSkipsMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MARKFORGE_HOME", home)

	valid := filepath.Join(home, "valid")
	if err := os.MkdirAll(valid, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(valid, config.FileName), []byte("site:\n  title: ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 先记录一个不存在的目录，再记录有效站点
	if err := Touch(filepath.Join(home, "missing"), "已删除"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "missing", config.FileName)); !os.IsNotExist(err) {
		t.Fatal("测试前提：missing 站点不应存在")
	}
	if err := Touch(valid, "有效站点"); err != nil {
		t.Fatal(err)
	}

	got, ok := MostRecent()
	if !ok {
		t.Fatal("应能找到有效站点")
	}
	if filepath.Clean(got) != filepath.Clean(valid) {
		t.Fatalf("应跳过缺失的站点，实际 %q", got)
	}
	if Exists(filepath.Join(home, "missing")) {
		t.Fatal("缺失站点 Exists 应为 false")
	}
}

func TestRemove(t *testing.T) {
	t.Setenv("MARKFORGE_HOME", t.TempDir())
	_ = Touch("/sites/a", "A")
	_ = Touch("/sites/b", "B")
	if err := Remove("/sites/a"); err != nil {
		t.Fatal(err)
	}
	list, _ := Load()
	if len(list) != 1 || list[0].Root != filepath.Clean("/sites/b") {
		t.Fatalf("移除后应只剩 B，实际 %+v", list)
	}
}
