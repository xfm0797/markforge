package app

import (
	"fmt"
	"path/filepath"
	"testing"
)

// BenchmarkPostsSearch 衡量文章列表 + 全文搜索的开销。
// 搜索框每输入一个字符都会走这条路径，因此命中索引缓存后应保持在毫秒级。
func BenchmarkPostsSearch(b *testing.B) {
	root := filepath.Join(b.TempDir(), "blog")
	a, err := Create(root, nil)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := a.CreatePost(fmt.Sprintf("性能测试文章 %d", i), "post", false); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := a.Posts("性能", true)
		if err != nil {
			b.Fatal(err)
		}
		if len(res) == 0 {
			b.Fatal("搜索结果为空")
		}
	}
}
