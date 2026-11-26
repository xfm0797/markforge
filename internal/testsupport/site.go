// Package testsupport 为测试提供隔离的站点副本与仓库路径定位。
//
// 背景：examples/blog 是仓库内的示例站点，build / server 两个包的测试都会触发
// 真实构建，往 dist/ 和 .markforge/ 里写文件。`go test ./...` 默认按包并行执行，
// 若多个包共用这份目录，就会出现「A 包正在写 sitemap.xml，B 包刚把 dist 删掉」
// 之类的随机失败（-race 下更容易触发）。因此所有需要真实站点的测试都改为在
// t.TempDir() 的独立副本上操作，仓库里不再残留 dist/ 与缓存。
package testsupport

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// RepoRoot 返回仓库根目录（即包含 go.mod 的目录）。
func RepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试辅助代码的位置")
	}
	// 本文件位于 <root>/internal/testsupport/site.go，上跳两级即仓库根。
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("仓库根目录定位失败（%s）: %v", root, err)
	}
	return root
}

// ThemesDir 返回仓库内置主题目录。
func ThemesDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(RepoRoot(t), "themes")
}

// ExampleSite 把 examples/blog 复制到临时目录，返回副本根路径。
// 测试可以在副本里任意修改内容、反复构建，不会影响其他包或仓库本身。
func ExampleSite(t *testing.T) string {
	t.Helper()
	src := filepath.Join(RepoRoot(t), "examples", "blog")
	dst := filepath.Join(t.TempDir(), "blog")
	if err := CopyTree(src, dst); err != nil {
		t.Fatalf("复制示例站点失败: %v", err)
	}
	return dst
}

// CopyTree 递归复制目录，跳过构建产物（dist）与构建缓存（.markforge）。
func CopyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "dist" || rel == ".markforge" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
