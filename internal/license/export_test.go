package license

import "crypto/ecdsa"

// SetManagerPublicKeyForTest 允许外部测试用临时密钥替换验签公钥。
// 本文件只在测试构建时编译，不会进入正式二进制。
func SetManagerPublicKeyForTest(m *Manager, pub *ecdsa.PublicKey) {
	m.pub = pub
}
