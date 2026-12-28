package credentials

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// useTempHome 把凭据目录指向临时目录。
//
// 必须隔离：以前这个测试直接用 ~/.markforge/secrets.json，
// 跑一次测试就会覆盖开发者本机真实保存的部署 Token。
func useTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows
	return home
}

func TestFileStoreRoundTrip(t *testing.T) {
	useTempHome(t)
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

// TestFileStoreMultipleKeys 多平台 Token 必须互不干扰。
//
// 回归：旧实现整个文件只存一个 nonce，第二次 Set 会覆盖它，
// 导致先保存的条目再也解不开（AES-GCM 的 nonce 与密文不匹配）。
func TestFileStoreMultipleKeys(t *testing.T) {
	useTempHome(t)
	s, err := NewFile()
	if err != nil {
		t.Skip("无法创建文件存储:", err)
	}
	tokens := map[string]string{
		"deploy:github":     "ghp_aaaaaaaaaaaaaaaa",
		"deploy:netlify":    "nlp_bbbbbbbbbbbbbbbb",
		"deploy:cloudflare": "cf_cccccccccccccccc",
		"deploy:vercel":     "vc_dddddddddddddddd",
	}
	for k, v := range tokens {
		if err := s.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for k, want := range tokens {
		got, err := s.Get(k)
		if err != nil {
			t.Fatalf("%s 读取失败: %v", k, err)
		}
		if got != want {
			t.Errorf("%s 值不匹配: %s", k, got)
		}
	}
	// 更新其中一个不能影响其他
	if err := s.Set("deploy:github", "ghp_updated"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("deploy:netlify"); got != tokens["deploy:netlify"] {
		t.Errorf("更新其他条目后 netlify 值被破坏: %s", got)
	}
	// 重新打开存储（模拟重启）后仍然可读
	s2, err := NewFile()
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range tokens {
		if k == "deploy:github" {
			continue
		}
		if got, err := s2.Get(k); err != nil || got != want {
			t.Errorf("重启后 %s 读取异常: %q, %v", k, got, err)
		}
	}
	// 磁盘上不能出现明文
	raw, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".markforge", "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range tokens {
		if strings.Contains(string(raw), v) {
			t.Errorf("secrets.json 中出现明文 Token")
		}
	}
}

// TestFileStoreLegacyMigration 旧格式（文件级 nonce + 密文字符串）要能继续读。
func TestFileStoreLegacyMigration(t *testing.T) {
	home := useTempHome(t)
	dir := filepath.Join(home, ".markforge")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if err := os.WriteFile(filepath.Join(dir, ".key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	nonce := []byte("123456789012")
	f := &fileStore{path: filepath.Join(dir, "secrets.json"), key: key}
	ct, err := f.encrypt([]byte("legacy-token"), nonce)
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"version": 1,
		"nonce":   base64.StdEncoding.EncodeToString(nonce),
		"items":   map[string]string{"deploy:github": base64.StdEncoding.EncodeToString(ct)},
	}
	data, _ := json.MarshalIndent(legacy, "", "  ")
	if err := os.WriteFile(f.path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := f.Get("deploy:github")
	if err != nil {
		t.Fatalf("旧格式读取失败: %v", err)
	}
	if got != "legacy-token" {
		t.Errorf("旧格式值不匹配: %s", got)
	}
	// 写入一条新记录 → 旧条目应被升级为新结构并仍可读
	if err := f.Set("deploy:vercel", "new-token"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Get("deploy:github"); err != nil || got != "legacy-token" {
		t.Errorf("升级后旧条目不可读: %q, %v", got, err)
	}
	if got, err := f.Get("deploy:vercel"); err != nil || got != "new-token" {
		t.Errorf("新条目不可读: %q, %v", got, err)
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
