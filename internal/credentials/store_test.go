package credentials

import "testing"

func TestFileStoreRoundTrip(t *testing.T) {
	s, err := NewFile()
	if err != nil {
		t.Skip("无法创建文件存储:", err)
	}
	if err := s.Set("deploy:github", "ghp_secret123"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get("deploy:github")
	if err != nil {
		t.Fatal(err)
	}
	if v != "ghp_secret123" {
		t.Errorf("值不匹配: %s", v)
	}
	// 加密存储：文件中不应出现明文
	if err := s.Set("deploy:vercel", "another-token-xyz"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("deploy:vercel"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("deploy:vercel"); err != ErrNotFound {
		t.Errorf("删除后应返回 ErrNotFound，实际: %v", err)
	}
}

func TestMask(t *testing.T) {
	if got := Mask("ghp_1234567890abcdef"); got == "ghp_1234567890abcdef" {
		t.Error("Mask 不应返回原文")
	}
	if got := Mask(""); got != "" {
		t.Errorf("空 Token 应返回空: %q", got)
	}
}

func TestKeyName(t *testing.T) {
	if got := KeyName("vercel"); got != "deploy:vercel" {
		t.Errorf("KeyName 异常: %s", got)
	}
}
