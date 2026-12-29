<?php
declare(strict_types=1);

/**
 * 生成 ECDSA P-256 密钥对。
 *
 * 用法：php bin/genkey.php [目录，默认 ./keys]
 *
 * 生成后：
 *   1. 把 private.pem 放到服务器安全目录，并写入 config.php 的 private_key_path；
 *   2. 把 public.pem 的内容替换到客户端 internal/license/keys.go 的
 *      DefaultPublicKeyPEM，然后重新构建客户端。
 */

require __DIR__ . '/../lib/License.php';

use MarkForge\License;

$dir = $argv[1] ?? dirname(__DIR__) . '/keys';
if (!is_dir($dir) && !mkdir($dir, 0700, true) && !is_dir($dir)) {
    fwrite(STDERR, "无法创建目录: {$dir}\n");
    exit(1);
}

try {
    $pair = License::generateKeyPair();
} catch (Throwable $e) {
    fwrite(STDERR, $e->getMessage() . "\n");
    exit(1);
}

$privatePath = rtrim($dir, '/') . '/private.pem';
$publicPath = rtrim($dir, '/') . '/public.pem';
if (file_put_contents($privatePath, $pair['private']) === false || !chmod($privatePath, 0600)) {
    fwrite(STDERR, "写入私钥失败: {$privatePath}\n");
    exit(1);
}
if (file_put_contents($publicPath, $pair['public']) === false) {
    fwrite(STDERR, "写入公钥失败: {$publicPath}\n");
    exit(1);
}

echo "已生成密钥对：\n";
echo "  私钥 {$privatePath}（仅授权服务端持有，权限 0600）\n";
echo "  公钥 {$publicPath}\n\n";
echo "把下面这行写入 config.php 的 private_key_path：\n";
echo "  " . var_export($privatePath, true) . "\n\n";
echo "并把下面的公钥替换到客户端 internal/license/keys.go 的 DefaultPublicKeyPEM：\n\n";
echo $pair['public'];
