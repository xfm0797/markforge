本目录只保留默认发布用的公钥（public.pem），与客户端
internal/license/keys.go 的 DefaultPublicKeyPEM 成对，仓库不携带签发自用的私钥。

部署授权服务端时：

1. 执行 `php bin/genkey.php keys` 生成新的密钥对（keys/ 已被 .gitignore 忽略）；
2. 私钥留在服务端，路径写入 config.php 的 private_key_path；
3. 用生成的 public.pem 替换客户端 internal/license/keys.go 的
   DefaultPublicKeyPEM 后重新构建客户端。

注意：更换密钥后旧授权码将无法验签，已有授权需要重新签发。
