package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTrashRestore 删除应进入回收站并可原路径恢复。
func TestTrashRestore(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePost("回收站测试", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.GetPost(rel)
	if err != nil {
		t.Fatal(err)
	}
	raw := got["raw"].(string)

	if err := a.DeletePost(rel); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
		t.Fatalf("删除后文件仍存在: %v", err)
	}

	list, err := a.Trash()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("回收站应有 1 条，实际 %d", len(list))
	}
	if list[0].Title != "回收站测试" {
		t.Errorf("回收站标题解析错误: %q", list[0].Title)
	}
	if list[0].OriginalPath != rel {
		t.Errorf("原始路径错误: %q", list[0].OriginalPath)
	}

	restored, err := a.RestoreTrash(list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored != rel {
		t.Errorf("应恢复到原路径 %q，实际 %q", rel, restored)
	}
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != raw {
		t.Error("恢复后的内容与删除前不一致")
	}
	if again, _ := a.Trash(); len(again) != 0 {
		t.Errorf("恢复后回收站应为空，实际 %d", len(again))
	}
}

// TestTrashRestoreConflict 原路径被占用时必须换名，不能覆盖现有文章。
func TestTrashRestoreConflict(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePost("冲突恢复", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeletePost(rel); err != nil {
		t.Fatal(err)
	}
	// 占用原路径
	if err := os.WriteFile(filepath.Join(root, rel), []byte("---\ntitle: 新文章\n---\n\n新内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, _ := a.Trash()
	restored, err := a.RestoreTrash(list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored == rel {
		t.Fatal("原路径被占用时不应直接覆盖")
	}
	if !strings.Contains(restored, "-restored-") {
		t.Errorf("恢复路径应带 -restored- 标记: %q", restored)
	}
	data, _ := os.ReadFile(filepath.Join(root, rel))
	if !strings.Contains(string(data), "新内容") {
		t.Error("现有文章被覆盖")
	}
}

// TestPostHistoryAndRestore 保存前应留下旧版本，且可回滚。
func TestPostHistoryAndRestore(t *testing.T) {
	a, root := newTestApp(t)
	rel, err := a.CreatePost("版本历史", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := a.GetPost(rel)
	ver1 := got["version"].(string)
	raw1 := got["raw"].(string)

	raw2 := raw1 + "\n第二版\n"
	ver2, err := a.SavePost(rel, raw2, ver1)
	if err != nil {
		t.Fatal(err)
	}

	hist, err := a.PostHistory(rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 {
		t.Fatalf("应留下 1 个旧版本，实际 %d", len(hist))
	}
	if hist[0].Version != ver1 {
		t.Errorf("快照版本应为 %s，实际 %s", ver1, hist[0].Version)
	}

	// 读取快照内容
	snap, err := a.GetPostVersion(rel, hist[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap["raw"].(string) != raw1 {
		t.Error("快照内容与旧版本不一致")
	}

	// 回滚
	if _, err := a.RestorePostVersion(rel, hist[0].ID); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, rel))
	if string(data) != raw1 {
		t.Error("回滚后内容应为第一版")
	}
	// 回滚本身也应留下快照（第二版）
	hist2, _ := a.PostHistory(rel)
	if len(hist2) != 2 {
		t.Errorf("回滚后应有 2 个历史版本，实际 %d", len(hist2))
	}
	_ = ver2
}

// TestPostHistoryLimit 历史快照数量应有上限。
func TestPostHistoryLimit(t *testing.T) {
	a, _ := newTestApp(t)
	rel, err := a.CreatePost("历史上限", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := a.GetPost(rel)
	ver := got["version"].(string)
	raw := got["raw"].(string)
	for i := 0; i < maxHistoryPerPost+5; i++ {
		raw += "\nmore\n"
		v, err := a.SavePost(rel, raw, ver)
		if err != nil {
			t.Fatal(err)
		}
		ver = v
	}
	hist, err := a.PostHistory(rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) > maxHistoryPerPost {
		t.Errorf("历史应最多 %d 条，实际 %d", maxHistoryPerPost, len(hist))
	}
}

// TestDeleteMissingPost 删除不存在的文件应报错且不产生回收站条目。
func TestDeleteMissingPost(t *testing.T) {
	a, _ := newTestApp(t)
	if err := a.DeletePost("content/posts/nope.md"); err == nil {
		t.Fatal("删除不存在的文章应返回错误")
	}
	list, _ := a.Trash()
	if len(list) != 0 {
		t.Errorf("失败删除不应产生回收站条目，实际 %d", len(list))
	}
}
