package licenseserver

// DevPrivateKeyPEM 是本地开发用签发私钥，与客户端内置的
// license.DefaultPublicKeyPEM 成对，方便开箱即用地跑通签发 → 激活链路。
//
// 生产环境必须用自己的密钥：`markforge-license -gen-key <dir>` 生成后，
// 通过 -private-key 指定私钥启动服务端，并替换客户端内置公钥。
const DevPrivateKeyPEM = `-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgkmB7Ugs18bvQJK2L
Px75dlqTPdc5jcXfpl+UTQtnsJWhRANCAARvy11Q5snIS+5JylU+jHY9z4DmNUPv
SSp6iVZEfwg92d7YVoEpbxmsxNNNPOKdh897M33PLq9/O5VzKX9/p7hk
-----END PRIVATE KEY-----
`
