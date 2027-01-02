package license

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
)

// DefaultPublicKeyPEM 是客户端内置的验签公钥。
//
// 仓库只携带公钥，不包含对应的签发私钥。部署授权服务端时请用
// `php license-server/bin/genkey.php <dir>` 生成自己的密钥对，
// 私钥交给授权服务端（config.php 的 private_key_path），
// 并用生成的 public.pem 替换本常量后重新构建客户端。
const DefaultPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEb8tdUObJyEvuScpVPox2Pc+A5jVD
70kqeolWRH8IPdne2FaBKW8ZrMTTTTzinYfPezN9zy6vfzuVcyl/f6e4ZA==
-----END PUBLIC KEY-----
`

// ParsePublicKey 解析 PEM 编码的 ECDSA 公钥。
func ParsePublicKey(text string) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("公钥不是合法的 PEM")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("公钥不是 ECDSA 类型")
	}
	return pub, nil
}

// ParsePrivateKey 解析 PEM 编码的 ECDSA 私钥（PKCS#8 或 SEC1）。
func ParsePrivateKey(text string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("私钥不是合法的 PEM")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		priv, ok := key.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("私钥不是 ECDSA 类型")
		}
		return priv, nil
	}
	return x509.ParseECPrivateKey(block.Bytes)
}
