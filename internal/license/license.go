// Package license 实现离线 License 的签发与校验。
//
// 授权服务端持有私钥签发，客户端内置公钥验签；授权码本身即凭证，
// 校验过程不需要联网，用户把授权码粘贴到「设置 → 授权」即可激活。
package license

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Product 是授权绑定的产品标识，避免把其他产品的授权码拿来复用。
const Product = "markforge"

// 功能项。客户端按功能而不是版本号判断，后续拆分权益不必改协议。
const (
	FeatureDeploy = "deploy"
)

var (
	// ErrInvalid 授权码格式不正确（不是本产品签发的格式）。
	ErrInvalid = errors.New("授权码格式不正确")
	// ErrSignature 签名校验失败（被篡改，或不是本产品密钥签发）。
	ErrSignature = errors.New("授权码签名无效")
	// ErrWrongProduct 授权码属于其他产品。
	ErrWrongProduct = errors.New("授权码不属于本产品")
	// ErrExpired 授权已过期；此时仍会返回解析出的内容，便于界面展示到期时间。
	ErrExpired = errors.New("授权已过期")

	// ErrTrialRestricted 是试用版访问授权功能时的错误。
	ErrTrialRestricted = errors.New("试用版不支持部署，请在「设置 → 授权」中激活授权码后重试")

	// ErrWrongMachine 授权码已绑定到其他设备。
	ErrWrongMachine = errors.New("授权码已绑定其他设备")

	// ErrFeatureMissing 授权有效但不包含所需功能。
	ErrFeatureMissing = errors.New("当前授权不包含部署权限，请联系服务商升级授权")

	// ErrRevoked 授权已被服务端吊销。
	ErrRevoked = errors.New("授权已被吊销，请联系服务商")
)

// License 是授权载荷，签名后编码成授权码。
type License struct {
	ID        string    `json:"id"`
	Product   string    `json:"product"`
	Edition   string    `json:"edition"` // pro / team
	Features  []string  `json:"features"`
	IssuedTo  string    `json:"issuedTo"`
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt"` // 零值表示永久有效
	Machine   string    `json:"machine,omitempty"`
	// Server 是签发该授权的服务端地址，客户端用它做在线吊销校验；
	// 为空表示纯离线授权，不做联网确认。
	Server string `json:"server,omitempty"`
}

// HasFeature 判断授权是否包含某项功能（"*" 表示全部）。
func (l *License) HasFeature(name string) bool {
	for _, f := range l.Features {
		if f == name || f == "*" {
			return true
		}
	}
	return false
}

// Expired 判断在给定时间点是否已过期。
func (l *License) Expired(now time.Time) bool {
	return !l.ExpiresAt.IsZero() && now.After(l.ExpiresAt)
}

// 授权码格式：MF1.<base64url(payload)>.<base64url(signature)>
const tokenPrefix = "MF1"

var b64 = base64.RawURLEncoding

// Sign 用私钥签发授权码。
func Sign(priv *ecdsa.PrivateKey, l *License) (string, error) {
	if priv == nil {
		return "", errors.New("缺少签发私钥")
	}
	if l.Product == "" {
		l.Product = Product
	}
	if l.IssuedAt.IsZero() {
		l.IssuedAt = time.Now().UTC().Truncate(time.Second)
	}
	payload, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		return "", err
	}
	return tokenPrefix + "." + b64.EncodeToString(payload) + "." + b64.EncodeToString(sig), nil
}

// Verify 校验授权码。
//
// 签名正确但已过期时返回 (授权内容, ErrExpired)，方便界面提示到期时间。
func Verify(pub *ecdsa.PublicKey, token string, now time.Time) (*License, error) {
	if pub == nil {
		return nil, ErrSignature
	}
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] != tokenPrefix {
		return nil, ErrInvalid
	}
	payload, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalid
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, ErrInvalid
	}
	sum := sha256.Sum256(payload)
	if !ecdsa.VerifyASN1(pub, sum[:], sig) {
		return nil, ErrSignature
	}
	var l License
	if err := json.Unmarshal(payload, &l); err != nil {
		return nil, ErrInvalid
	}
	if l.Product != Product {
		return nil, ErrWrongProduct
	}
	if l.Expired(now) {
		return &l, ErrExpired
	}
	return &l, nil
}
