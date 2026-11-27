package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/markforge/markforge/internal/config"
)

func TestRecentProjects(t *testing.T) {
	t.Setenv("MARKFORGE_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, config.FileName), []byte("site:\n  title: T\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	touchRecent(root, "项目一")
	touchRecent(root, "项目一改名") // 同一路径应去重并置顶

	list := loadRecent()
	if len(list) != 1 {
		t.Fatalf("同一项目应只保留一条，实际 %d", len(list))
	}
	if list[0].Title != "项目一改名" {
		t.Errorf("标题未更新: %q", list[0].Title)
	}
	if got := mostRecentProject(); got != root {
		t.Errorf("mostRecentProject = %q, want %q", got, root)
	}

	// 路径失效时不应被选中
	gone := filepath.Join(t.TempDir(), "gone")
	touchRecent(gone, "已删除")
	if got := mostRecentProject(); got != root {
		t.Errorf("失效项目不应被选中，实际 %q", got)
	}
}
