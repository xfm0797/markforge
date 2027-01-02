<?php
declare(strict_types=1);

/**
 * 命令行签发授权码，便于批量或离线签发（不落库）。
 *
 * 用法：
 *   php bin/sign.php '{"id":"lic_manual","edition":"pro","issuedTo":"team@example.com","days":365}'
 *   php bin/sign.php '{"issuedTo":"x"}' /path/to/private.pem
 *
 * 注意：手工签发的记录不会进入数据库，吊销与列表里查不到。
 */

require __DIR__ . '/../lib/License.php';

use MarkForge\License;

$json = $argv[1] ?? '';
$payload = json_decode($json, true);
if (!is_array($payload)) {
    fwrite(STDERR, "用法: php bin/sign.php '<json 载荷>' [private-key.pem]\n");
    exit(1);
}

$keyPath = $argv[2] ?? dirname(__DIR__) . '/keys/private.pem';
if (!is_file($keyPath)) {
    fwrite(STDERR, "私钥不存在: {$keyPath}\n请先执行 php bin/genkey.php keys 生成密钥对，或用第二个参数指定私钥路径。\n");
    exit(1);
}

$days = (int) ($payload['days'] ?? 0);
unset($payload['days']);
if (!isset($payload['id'])) {
    $payload['id'] = 'lic_' . bin2hex(random_bytes(8));
}
if ($days > 0 && empty($payload['expiresAt'])) {
    $payload['expiresAt'] = gmdate('Y-m-d\TH:i:s\Z', time() + $days * 86400);
}

try {
    echo License::sign((string) file_get_contents($keyPath), $payload), "\n";
} catch (Throwable $e) {
    fwrite(STDERR, $e->getMessage() . "\n");
    exit(1);
}
