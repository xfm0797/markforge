开发用密钥对（**仅用于本地联调，生产必须替换**）。

- private.pem 与客户端内置的 license.DefaultPublicKeyPEM 成对，
  config.example.php 默认指向它，保证开箱即可跑通「签发 → 激活」。
- 生产环境执行 `php bin/genkey.php <目录>` 生成新密钥，
  私钥只放在服务端并用 config.php 的 private_key_path 指向，
  公钥替换客户端 internal/license/keys.go 的 DefaultPublicKeyPEM 后重新构建。

任何人拿到本仓库即可用这份私钥自签授权，切勿在正式发布中使用。
