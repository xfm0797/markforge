package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrashRestoreAndPurge(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	rel, err := a.CreatePost("回收站文章", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	if err := a.DeletePost(rel); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
		t.Error("删除后原文件仍然存在")
	}
	items := a.Trash()
	if len(items) != 1 {
		t.Fatalf("回收站应有 1 条记录，实际 %d", len(items))
	}
	item := items[0]
	if item.Path != rel || item.Title != "回收站文章" {
		t.Errorf("回收站元信息异常: %+v", item)
	}

	restored, err := a.RestoreTrash(item.ID)
	if err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	if restored != rel {
		t.Errorf("恢复路径异常: %s", restored)
	}
	got, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Error("恢复后的内容与原文件不一致")
	}
	if len(a.Trash()) != 0 {
		t.Error("恢复后回收站应为空")
	}

	// 彻底删除一条记录
	if err := a.DeletePost(rel); err != nil {
		t.Fatal(err)
	}
	items = a.Trash()
	if len(items) != 1 {
		t.Fatalf("回收站应有 1 条记录，实际 %d", len(items))
	}
	if err := a.DeleteTrash(items[0].ID); err != nil {
		t.Fatalf("彻底删除失败: %v", err)
	}
	if len(a.Trash()) != 0 {
		t.Error("彻底删除后回收站应为空")
	}

	// 清空回收站
	rel2, err := a.CreatePost("清空测试", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.DeletePost(rel2); err != nil {
		t.Fatal(err)
	}
	n, err := a.EmptyTrash()
	if err != nil || n != 1 {
		t.Fatalf("清空回收站异常: n=%d err=%v", n, err)
	}
	if len(a.Trash()) != 0 {
		t.Error("清空后回收站应为空")
	}

	// 非法 ID 不得穿越目录
	if _, err := a.RestoreTrash("../evil"); err == nil {
		t.Error("非法回收站 ID 未被拒绝")
	}
}

func TestPostHistoryAndRestore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	rel, err := a.CreatePost("历史文章", "post", false)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}

	v2 := string(v1) + "\n第二版\n"
	ver2, err := a.SavePost(rel, v2, contentVersion(v1))
	if err != nil {
		t.Fatalf("保存第二版失败: %v", err)
	}
	hist, err := a.PostHistory(rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 {
		t.Fatalf("应保留 1 个历史版本，实际 %d", len(hist))
	}
	if hist[0].Version != contentVersion(v1) {
		t.Error("历史快照内容不是第一版")
	}

	v3 := v2 + "\n第三版\n"
	if _, err := a.SavePost(rel, v3, ver2); err != nil {
		t.Fatalf("保存第三版失败: %v", err)
	}
	hist, err = a.PostHistory(rel)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("应保留 2 个历史版本，实际 %d", len(hist))
	}
	oldest := hist[len(hist)-1]

	res, err := a.RestorePostHistory(rel, oldest.ID)
	if err != nil {
		t.Fatalf("恢复历史版本失败: %v", err)
	}
	if res["raw"] != string(v1) {
		t.Error("恢复返回的内容不是第一版")
	}
	onDisk, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != string(v1) {
		t.Error("恢复后的磁盘内容不是第一版")
	}
	// 恢复前当前内容（第三版）应进入历史
	hist, _ = a.PostHistory(rel)
	if len(hist) != 3 {
		t.Errorf("恢复后历史应有 3 份，实际 %d", len(hist))
	}

	// 非法历史 ID 不得穿越目录
	if _, err := a.ReadPostHistory(rel, "../evil"); err == nil {
		t.Error("非法历史版本 ID 未被拒绝")
	}
}
