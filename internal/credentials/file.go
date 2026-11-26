package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
)

func randomKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

// ---------------------------------------------------------------------------
// 系统凭据库实现（Windows Credential Manager / macOS Keychain / Secret Service）
// 方法体在 store.go 中实现，这里不再重复。
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// 加密文件实现：AES-256-GCM
// ---------------------------------------------------------------------------

type secretFile struct {
	Version int               `json:"version"`
	Nonce   string            `json:"nonce"` // base64
	Items   map[string]string `json:"items"` // key -> base64(密文)
}

func (f *fileStore) read() (*secretFile, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		if os.IsNotExist(err) {
			return &secretFile{Version: 1, Items: map[string]string{}}, nil
		}
		return nil, err
	}
	var sf secretFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, fmt.Errorf("secrets.json 已损坏: %w", err)
	}
	if sf.Items == nil {
		sf.Items = map[string]string{}
	}
	return &sf, nil
}

func (f *fileStore) write(sf *secretFile) error {
	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

func (f *fileStore) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(f.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (f *fileStore) encrypt(plain []byte, nonce []byte) ([]byte, error) {
	g, err := f.gcm()
	if err != nil {
		return nil, err
	}
	return g.Seal(nil, nonce, plain, nil), nil
}

func (f *fileStore) decrypt(cipherText []byte, nonce []byte) ([]byte, error) {
	g, err := f.gcm()
	if err != nil {
		return nil, err
	}
	return g.Open(nil, nonce, cipherText, nil)
}

func (f *fileStore) Get(key string) (string, error) {
	sf, err := f.read()
	if err != nil {
		return "", err
	}
	raw, ok := sf.Items[key]
	if !ok {
		return "", ErrNotFound
	}
	ct, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	nonce, err := base64.StdEncoding.DecodeString(sf.Nonce)
	if err != nil {
		return "", err
	}
	plain, err := f.decrypt(ct, nonce)
	if err != nil {
		return "", fmt.Errorf("解密失败（密钥可能已更换）: %w", err)
	}
	return string(plain), nil
}

func (f *fileStore) Set(key, value string) error {
	sf, err := f.read()
	if err != nil {
		return err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	ct, err := f.encrypt([]byte(value), nonce)
	if err != nil {
		return err
	}
	sf.Version = 1
	sf.Nonce = base64.StdEncoding.EncodeToString(nonce)
	sf.Items[key] = base64.StdEncoding.EncodeToString(ct)
	return f.write(sf)
}

func (f *fileStore) Delete(key string) error {
	sf, err := f.read()
	if err != nil {
		return err
	}
	delete(sf.Items, key)
	return f.write(sf)
}

// Mask 对外展示时打码（仅显示末 4 位）。
func Mask(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 8 {
		return "••••" + token[len(token)-2:]
	}
	if len(token) > 40 {
		return token[:6] + "••••" + token[len(token)-4:]
	}
	return token[:4] + "••••" + token[len(token)-4:]
}
