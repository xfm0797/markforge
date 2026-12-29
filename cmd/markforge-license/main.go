// markforge-license 是 MarkForge 的授权服务端：签发、查询、校验与吊销授权码。
//
// 用法示例：
//
//	markforge-license -gen-key ./keys                     # 生成生产密钥对
//	markforge-license -addr 127.0.0.1:8787 -data licenses.json
//	markforge-license -private-key ./keys/private.pem -admin-token "$TOKEN"
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/markforge/markforge/internal/license"
	"github.com/markforge/markforge/internal/licenseserver"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8787", "监听地址")
	data := flag.String("data", "licenses.json", "授权记录存储文件")
	adminToken := flag.String("admin-token", os.Getenv("MF_LICENSE_ADMIN_TOKEN"), "管理接口令牌（留空则随机生成并打印）")
	privateKey := flag.String("private-key", "", "签发私钥 PEM 路径（留空使用开发密钥）")
	genDir := flag.String("gen-key", "", "生成密钥对到指定目录后退出")
	flag.Parse()

	if *genDir != "" {
		if err := generateKeys(*genDir); err != nil {
			log.Fatalf("生成密钥失败: %v", err)
		}
		return
	}

	priv, err := loadPrivateKey(*privateKey)
	if err != nil {
		log.Fatalf("加载签发私钥失败: %v", err)
	}
	if *privateKey == "" {
		log.Print("警告：正在使用开发密钥签发授权，仅可用于本地测试；生产请用 -gen-key 生成并指定 -private-key")
	}

	store, err := licenseserver.OpenStore(*data)
	if err != nil {
		log.Fatalf("打开授权存储失败: %v", err)
	}

	token := *adminToken
	if token == "" {
		token = randomToken()
		log.Printf("未提供 -admin-token，本次使用随机管理令牌: %s", token)
	}

	srv, err := licenseserver.New(licenseserver.Options{
		AdminToken: token,
		PrivateKey: priv,
		Store:      store,
	})
	if err != nil {
		log.Fatalf("启动失败: %v", err)
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("授权服务端已启动: http://%s （管理页 / ，数据文件 %s）", *addr, nonEmpty(*data, "内存"))
	if err := httpSrv.ListenAndServe(); err != nil {
		log.Fatalf("服务退出: %v", err)
	}
}

func loadPrivateKey(path string) (*ecdsa.PrivateKey, error) {
	if path == "" {
		return license.ParsePrivateKey(licenseserver.DevPrivateKeyPEM)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return license.ParsePrivateKey(string(data))
}

// generateKeys 生成 ECDSA P-256 密钥对，并打印需要内置到客户端的公钥。
func generateKeys(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return err
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	privPath := filepath.Join(dir, "private.pem")
	pubPath := filepath.Join(dir, "public.pem")
	if err := os.WriteFile(privPath, privPEM, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pubPath, pubPEM, 0o644); err != nil {
		return err
	}
	fmt.Printf("已生成密钥对：\n  私钥 %s（请只交给授权服务端保管）\n  公钥 %s\n\n", privPath, pubPath)
	fmt.Printf("把下面的公钥替换到 internal/license/keys.go 的 DefaultPublicKeyPEM 后重新构建客户端：\n\n%s", pubPEM)
	return nil
}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
