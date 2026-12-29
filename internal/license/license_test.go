package license_test

import (
	"crypto/ecdsa"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/markforge/markforge/internal/license"
	"github.com/markforge/markforge/internal/licenseserver"
)

func devKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	priv, err := license.ParsePrivateKey(licenseserver.DevPrivateKeyPEM)
	if err != nil {
		t.Fatalf("解析开发私钥失败: %v", err)
	}
	return priv
}

func builtinPub(t *testing.T) *ecdsa.PublicKey {
	t.Helper()
	pub, err := license.ParsePublicKey(license.DefaultPublicKeyPEM)
	if err != nil {
		t.Fatalf("解析内置公钥失败: %v", err)
	}
	return pub
}

// TestDevKeyMatchesClientKey 开发私钥必须与客户端内置公钥成对，
// 否则本地起的授权服务端签出来的码在客户端一律验签失败。
func TestDevKeyMatchesClientKey(t *testing.T) {
	key, err := license.Sign(devKey(t), &license.License{ID: "lic_1", Edition: "pro", Features: []string{license.FeatureDeploy}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := license.Verify(builtinPub(t), key, time.Now())
	if err != nil {
		t.Fatalf("内置公钥无法验证开发私钥签发的授权: %v", err)
	}
	if l.ID != "lic_1" || !l.HasFeature(license.FeatureDeploy) {
		t.Errorf("授权内容不匹配: %+v", l)
	}
}

func TestVerifyTampered(t *testing.T) {
	token, err := license.Sign(devKey(t), &license.License{ID: "lic_2", Edition: "pro"})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	// 改动载荷（模拟用户手工改到期时间）
	tampered := parts[0] + "." + parts[1][:len(parts[1])-2] + "AA" + "." + parts[2]
	if _, err := license.Verify(builtinPub(t), tampered, time.Now()); !errors.Is(err, license.ErrSignature) {
		t.Errorf("篡改载荷应报签名错误，实际: %v", err)
	}
	if _, err := license.Verify(builtinPub(t), "not-a-token", time.Now()); !errors.Is(err, license.ErrInvalid) {
		t.Errorf("非法格式应报格式错误，实际: %v", err)
	}
}

func TestVerifyExpired(t *testing.T) {
	token, err := license.Sign(devKey(t), &license.License{
		ID: "lic_3", Edition: "pro",
		ExpiresAt: time.Now().Add(-24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := license.Verify(builtinPub(t), token, time.Now())
	if !errors.Is(err, license.ErrExpired) {
		t.Fatalf("应报过期，实际: %v", err)
	}
	if l == nil || l.ID != "lic_3" {
		t.Errorf("过期时仍应返回授权内容: %+v", l)
	}
}

func TestVerifyWrongProduct(t *testing.T) {
	token, err := license.Sign(devKey(t), &license.License{ID: "lic_4", Product: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := license.Verify(builtinPub(t), token, time.Now()); !errors.Is(err, license.ErrWrongProduct) {
		t.Errorf("应报产品不匹配，实际: %v", err)
	}
}

// TestManagerLifecycle 试用 → 激活 → 停用 的完整链路，且授权文件权限为 0600。
func TestManagerLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "license.key")
	m := license.NewManager(path)

	st := m.Status()
	if st.Licensed || !st.Trial || st.Edition != "trial" {
		t.Fatalf("未激活时应为试用版: %+v", st)
	}
	if m.Licensed() {
		t.Error("未激活时 Licensed 应为 false")
	}

	token, err := license.Sign(devKey(t), &license.License{
		ID: "lic_5", Edition: "pro", Features: []string{license.FeatureDeploy}, IssuedTo: "张三",
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err = m.Activate(token)
	if err != nil {
		t.Fatalf("激活失败: %v", err)
	}
	if !st.Licensed || !m.Licensed() || st.Edition != "pro" || st.IssuedTo != "张三" {
		t.Fatalf("激活后状态异常: %+v", st)
	}
	if st.ExpiresAt != nil {
		t.Errorf("永久授权不应有到期时间: %v", st.ExpiresAt)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("授权文件权限应为 0600，实际 %o", perm)
	}

	// 重新创建 Manager（模拟重启）后仍可读取
	if !license.NewManager(path).Licensed() {
		t.Error("重启后应保持已授权")
	}

	if err := m.Deactivate(); err != nil {
		t.Fatal(err)
	}
	if m.Licensed() {
		t.Error("停用后应回到试用版")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("停用后应删除授权文件: %v", err)
	}
}

func TestManagerRejectsInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "license.key")
	m := license.NewManager(path)
	if _, err := m.Activate("MF1.bad.bad"); !errors.Is(err, license.ErrSignature) {
		t.Errorf("非法授权码应被拒绝，实际: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("校验失败不应写出授权文件")
	}
}

// TestManagerExpiredLicense 过期授权保存下来也只算试用，并且提示到期时间。
func TestManagerExpiredLicense(t *testing.T) {
	path := filepath.Join(t.TempDir(), "license.key")
	m := license.NewManager(path)
	token, err := license.Sign(devKey(t), &license.License{
		ID: "lic_6", Edition: "pro", ExpiresAt: time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Activate(token); !errors.Is(err, license.ErrExpired) {
		t.Errorf("激活过期授权应返回过期错误，实际: %v", err)
	}
	st := m.Status()
	if st.Licensed || !st.Trial {
		t.Fatalf("过期授权应为试用版: %+v", st)
	}
	if !strings.Contains(st.Reason, "过期") {
		t.Errorf("应提示已过期，实际: %q", st.Reason)
	}
	if st.ExpiresAt == nil {
		t.Error("应保留到期时间供界面展示")
	}
}
