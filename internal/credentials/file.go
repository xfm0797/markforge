package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func randomKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

// ---------------------------------------------------------------------------
// 加密文件实现：AES-256-GCM
// ---------------------------------------------------------------------------

// secretFile 是磁盘上的加密凭据集合。
//
// 每条记录各自保存 nonce：旧实现只在文件级存一个 nonce，第二次 Set 会把它
// 覆盖成新值，于是先前写入的条目再也解不开——配好 GitHub 再填 Netlify，
// GitHub 的 Token 就失效了。
type secretFile struct {
	Version int                   `json:"version"`
	Items   map[string]secretItem `json:"items"`
}

// secretItem 是一条凭据的密文与它自己的 nonce（均为 base64）。
type secretItem struct {
	Nonce string `json:"nonce"`
	Data  string `json:"data"`
}

// legacySecretFile 兼容旧格式：文件级 nonce + 条目直接是密文字符串。
type legacySecretFile struct {
	Version int                        `json:"version"`
	Nonce   string                     `json:"nonce"`
	Items   map[string]json.RawMessage `json:"items"`
}

func (f *fileStore) read() (*secretFile, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		if os.IsNotExist(err) {
			return &secretFile{Version: 1, Items: map[string]secretItem{}}, nil
		}
		return nil, err
	}
	var raw legacySecretFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("secrets.json 已损坏: %w", err)
	}
	sf := &secretFile{Version: 1, Items: make(map[string]secretItem, len(raw.Items))}
	for key, val := range raw.Items {
		var item secretItem
		if err := json.Unmarshal(val, &item); err == nil && item.Nonce != "" {
			sf.Items[key] = item
			continue
		}
		// 旧格式：密文 + 文件级 nonce。读时补到条目上，
		// 下一次 write 就会把它升级成新结构。
		var legacy string
		if err := json.Unmarshal(val, &legacy); err != nil {
			continue
		}
		sf.Items[key] = secretItem{Nonce: raw.Nonce, Data: legacy}
	}
	return sf, nil
}

func (f *fileStore) write(sf *secretFile) error {
	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	// 临时文件必须唯一：两个窗口同时保存 Token 时，固定名字会互相截断。
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".secrets-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, f.path)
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
	f.mu.Lock()
	defer f.mu.Unlock()
	sf, err := f.read()
	if err != nil {
		return "", err
	}
	item, ok := sf.Items[key]
	if !ok {
		return "", ErrNotFound
	}
	ct, err := base64.StdEncoding.DecodeString(item.Data)
	if err != nil {
		return "", err
	}
	nonce, err := base64.StdEncoding.DecodeString(item.Nonce)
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
	f.mu.Lock()
	defer f.mu.Unlock()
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
	sf.Items[key] = secretItem{
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		Data:  base64.StdEncoding.EncodeToString(ct),
	}
	return f.write(sf)
}

func (f *fileStore) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	sf, err := f.read()
	if err != nil {
		return err
	}
	if _, ok := sf.Items[key]; !ok {
		return nil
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
