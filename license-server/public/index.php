<?php
declare(strict_types=1);

/**
 * MarkForge 授权服务端入口。
 *
 * 接口（与客户端/管理页约定）：
 *   GET  /                     管理页
 *   GET  /api/health           健康检查
 *   POST /api/licenses         签发授权（需管理令牌）
 *   GET  /api/licenses         授权列表（需管理令牌）
 *   POST /api/licenses/revoke  吊销/恢复（需管理令牌）
 *   POST /api/licenses/verify  校验授权码（公开）
 *
 * 部署：Web 根目录指向本 public 目录；复制 ../config.example.php 为
 * ../config.php 并配置 admin_token、private_key_path、db_path。
 */

require __DIR__ . '/../lib/License.php';
require __DIR__ . '/../lib/Store.php';
require __DIR__ . '/../lib/AdminPage.php';

use MarkForge\License;
use MarkForge\Store;

const MAX_BODY_BYTES = 1048576;

// ---------------------------------------------------------------------------
// 启动自检：配置、私钥、数据库
// ---------------------------------------------------------------------------

$configFile = dirname(__DIR__) . '/config.php';
if (!is_file($configFile)) {
    fail(500, '缺少配置文件：请复制 config.example.php 为 config.php 并填写');
}
$config = require $configFile;
if (!is_array($config)) {
    fail(500, 'config.php 必须返回配置数组');
}

$adminToken = trim((string) ($config['admin_token'] ?? ''));
if ($adminToken === '' || $adminToken === 'CHANGE_ME') {
    fail(500, '请先在 config.php 中设置 admin_token（建议 openssl rand -hex 24）');
}

$privateKeyPath = (string) ($config['private_key_path'] ?? '');
if ($privateKeyPath === '' || !is_file($privateKeyPath)) {
    fail(500, '签发私钥不存在，请检查 config.php 的 private_key_path');
}
$privateKeyPem = (string) file_get_contents($privateKeyPath);
$pkey = openssl_pkey_get_private($privateKeyPem);
if ($pkey === false) {
    fail(500, '签发私钥无法解析，请确认是 ECDSA P-256 的 PEM 文件');
}
$publicKeyPem = openssl_pkey_get_details($pkey)['key'] ?? '';

$dbPath = (string) ($config['db_path'] ?? (dirname(__DIR__) . '/storage/licenses.sqlite'));
// 写进授权码的服务端地址：客户端据此做在线吊销校验
$publicUrl = trim((string) ($config['public_url'] ?? ''));
try {
    $store = new Store($dbPath);
} catch (Throwable $e) {
    fail(500, '数据库不可用: ' . $e->getMessage());
}

// ---------------------------------------------------------------------------
// 路由
// ---------------------------------------------------------------------------

$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
$path = route_path();

if (($path === '/' || $path === '/index.php') && $method === 'GET') {
    header('Content-Type: text/html; charset=utf-8');
    header('Cache-Control: no-store');
    // 管理页只有内联样式与脚本，收紧 CSP，避免任何外链与内嵌框架
    header("Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'");
    header('X-Frame-Options: DENY');
    header('X-Content-Type-Options: nosniff');
    header('Referrer-Policy: no-referrer');
    echo MarkForge\admin_page();
    exit;
}

if ($path === '/api/health' && $method === 'GET') {
    json_out(200, ['ok' => true]);
}

if ($path === '/api/licenses' && $method === 'POST') {
    require_admin($adminToken);
    issue($store, $privateKeyPem, $publicUrl);
}

if ($path === '/api/licenses' && $method === 'GET') {
    require_admin($adminToken);
    $limit = (int) ($_GET['limit'] ?? 200);
    json_out(200, ['records' => $store->all($limit)]);
}

if ($path === '/api/licenses/revoke' && $method === 'POST') {
    require_admin($adminToken);
    revoke($store);
}

if ($path === '/api/licenses/verify' && $method === 'POST') {
    verify_license($store, $publicKeyPem);
}

fail(404, '接口不存在');

// ---------------------------------------------------------------------------
// 处理函数
// ---------------------------------------------------------------------------

/** 签发授权 */
function issue(Store $store, string $privateKeyPem, string $publicUrl): void
{
    $req = read_json();
    $issuedTo = trim((string) ($req['issuedTo'] ?? ''));
    if ($issuedTo === '') {
        json_out(400, ['error' => 'issuedTo 不能为空']);
    }
    $days = (int) ($req['days'] ?? 0);
    if ($days < 0) {
        json_out(400, ['error' => 'days 不能为负数']);
    }
    $edition = trim((string) ($req['edition'] ?? '')) ?: 'pro';
    $features = $req['features'] ?? null;
    if (!is_array($features) || $features === []) {
        $features = [License::FEATURE_DEPLOY];
    }
    $features = array_values(array_map('strval', $features));

    // 设备指纹由客户端「设置 → 授权」展示，32 位十六进制；
    // 留空表示不绑定设备，授权码可在任意机器激活。
    $machine = trim((string) ($req['machine'] ?? ''));
    if ($machine !== '' && preg_match('/^[a-f0-9]{32}$/i', $machine) !== 1) {
        json_out(400, ['error' => 'machine 必须是 32 位十六进制设备指纹']);
    }

    $license = [
        'id'       => 'lic_' . bin2hex(random_bytes(8)),
        'product'  => License::PRODUCT,
        'edition'  => $edition,
        'features' => $features,
        'issuedTo' => $issuedTo,
        'issuedAt' => gmdate('Y-m-d\TH:i:s\Z'),
    ];
    if ($days > 0) {
        $license['expiresAt'] = gmdate('Y-m-d\TH:i:s\Z', time() + $days * 86400);
    }
    if ($machine !== '') {
        $license['machine'] = strtolower($machine);
    }
    // 带上服务端地址，客户端才能在授权被吊销后实时降级
    $server = $publicUrl !== '' ? rtrim($publicUrl, '/') : base_url();
    if ($server !== '') {
        $license['server'] = $server;
    }

    try {
        $token = License::sign($privateKeyPem, $license);
    } catch (Throwable $e) {
        error_log('markforge-license: 签发失败: ' . $e->getMessage());
        json_out(500, ['error' => '签发失败，请查看服务端日志']);
    }

    // 以签名后的载荷为准入库（sign 会补齐 product/issuedAt 等字段）
    $payload = License::payload($token) ?? $license;

    try {
        $record = $store->save($payload, $token);
    } catch (Throwable $e) {
        error_log('markforge-license: 保存授权失败: ' . $e->getMessage());
        json_out(500, ['error' => '保存授权记录失败，请查看服务端日志']);
    }
    json_out(201, ['record' => $record]);
}

/** 吊销 / 恢复授权 */
function revoke(Store $store): void
{
    $req = read_json();
    $id = trim((string) ($req['id'] ?? ''));
    if ($id === '') {
        json_out(400, ['error' => 'id 不能为空']);
    }
    $revoked = array_key_exists('revoked', $req) ? (bool) $req['revoked'] : true;
    $record = $store->setRevoked($id, $revoked);
    if ($record === null) {
        json_out(404, ['error' => '授权不存在']);
    }
    json_out(200, ['record' => $record]);
}

/**
 * 校验授权码。
 *
 * 离线客户端感知不到吊销，这里给出服务端的权威结论，供客服/支持使用。
 */
function verify_license(Store $store, string $publicKeyPem): void
{
    $req = read_json();
    $result = License::verify($publicKeyPem, (string) ($req['key'] ?? ''));

    $resp = [
        'licensed' => false,
        'expired'  => $result['expired'],
        'revoked'  => false,
        'reason'   => '',
    ];
    if ($result['license'] !== null) {
        $resp['license'] = $result['license'];
        // 是否绑定设备：离线客户端自行校验，这里显式回给客服人员判断
        $resp['machineBound'] = !empty($result['license']['machine']);
    }
    if ($result['error'] !== null) {
        $resp['reason'] = $result['error'];
    } else {
        $resp['licensed'] = true;
        $id = (string) ($result['license']['id'] ?? '');
        $record = $id === '' ? null : $store->get($id);
        if ($record !== null && $record['revoked']) {
            $resp['licensed'] = false;
            $resp['revoked'] = true;
            $resp['reason'] = '授权已被吊销';
        }
    }
    json_out(200, $resp);
}

// ---------------------------------------------------------------------------
// 工具函数
// ---------------------------------------------------------------------------

/** 推断对外访问地址（未配置 public_url 时使用） */
function base_url(): string
{
    $https = (!empty($_SERVER['HTTPS']) && $_SERVER['HTTPS'] !== 'off')
        || ($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '') === 'https';
    $host = (string) ($_SERVER['HTTP_HOST'] ?? '');
    if ($host === '') {
        return '';
    }
    $script = str_replace('\\', '/', $_SERVER['SCRIPT_NAME'] ?? '/index.php');
    $dir = rtrim(dirname($script), '/');
    if ($dir === '/' || $dir === '.') {
        $dir = '';
    }
    return ($https ? 'https://' : 'http://') . $host . $dir;
}

/** 计算去掉部署子目录后的请求路径 */function route_path(): string
{
    $script = str_replace('\\', '/', $_SERVER['SCRIPT_NAME'] ?? '/');
    $base = rtrim(dirname($script), '/');
    $path = parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH);
    $path = is_string($path) && $path !== '' ? $path : '/';
    if ($base !== '' && $base !== '/' && str_starts_with($path, $base)) {
        $path = substr($path, strlen($base));
    }
    return '/' . ltrim($path, '/');
}

function require_admin(string $expected): void
{
    $given = '';
    $auth = $_SERVER['HTTP_AUTHORIZATION'] ?? $_SERVER['REDIRECT_HTTP_AUTHORIZATION'] ?? '';
    if (is_string($auth) && str_starts_with($auth, 'Bearer ')) {
        $given = trim(substr($auth, 7));
    } elseif (isset($_SERVER['HTTP_X_ADMIN_TOKEN'])) {
        $given = trim((string) $_SERVER['HTTP_X_ADMIN_TOKEN']);
    }
    if ($given === '' || !hash_equals($expected, $given)) {
        json_out(401, ['error' => '管理令牌无效']);
    }
}

/** 读取并解析 JSON 请求体 */
function read_json(): array
{
    $raw = file_get_contents('php://input', false, null, 0, MAX_BODY_BYTES + 1);
    if ($raw === false) {
        json_out(400, ['error' => '读取请求体失败']);
    }
    if (strlen($raw) > MAX_BODY_BYTES) {
        json_out(413, ['error' => '请求体过大']);
    }
    if (trim($raw) === '') {
        return [];
    }
    $data = json_decode($raw, true);
    if (!is_array($data)) {
        json_out(400, ['error' => '请求体不是合法 JSON']);
    }
    return $data;
}

function json_out(int $code, array $data): void
{
    http_response_code($code);
    header('Content-Type: application/json; charset=utf-8');
    header('Cache-Control: no-store');
    header('X-Content-Type-Options: nosniff');
    echo json_encode($data, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    exit;
}

function fail(int $code, string $message): void
{
    json_out($code, ['error' => $message]);
}
