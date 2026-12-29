<?php
declare(strict_types=1);

namespace MarkForge;

/**
 * 离线 License 的签发与校验。
 *
 * 授权码格式与 Go 客户端 internal/license 完全一致：
 *   MF1.<base64url(payload JSON)>.<base64url(ECDSA-P256-SHA256 DER 签名)>
 *
 * 因此 PHP 服务端签发的授权码，客户端可直接用内置公钥离线验签。
 */
final class License
{
    public const PRODUCT = 'markforge';
    public const PREFIX = 'MF1';

    /** 功能项，与 Go 侧常量保持一致 */
    public const FEATURE_DEPLOY = 'deploy';

    public static function base64url(string $raw): string
    {
        return rtrim(strtr(base64_encode($raw), '+/', '-_'), '=');
    }

    public static function base64urlDecode(string $text): ?string
    {
        $b = strtr($text, '-_', '+/');
        $pad = strlen($b) % 4;
        if ($pad > 0) {
            $b .= str_repeat('=', 4 - $pad);
        }
        $out = base64_decode($b, true);
        return $out === false ? null : $out;
    }

    /**
     * 签发授权码。
     *
     * @param string $privateKeyPem PKCS#8 或 SEC1 格式的 ECDSA 私钥
     * @param array  $license       id/edition/features/issuedTo/expiresAt/machine
     */
    public static function sign(string $privateKeyPem, array $license): string
    {
        $license['product'] = $license['product'] ?? self::PRODUCT;
        $license['issuedAt'] = $license['issuedAt'] ?? gmdate('Y-m-d\TH:i:s\Z');
        if (!isset($license['features']) || !is_array($license['features'])) {
            $license['features'] = [self::FEATURE_DEPLOY];
        }
        $license['features'] = array_values($license['features']);
        // 永久授权不写 expiresAt：Go 侧解析为零值时间即视为永久有效
        if (empty($license['expiresAt'])) {
            unset($license['expiresAt']);
        }
        if (empty($license['machine'])) {
            unset($license['machine']);
        }

        $payload = json_encode($license, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        if ($payload === false) {
            throw new \RuntimeException('授权载荷序列化失败');
        }
        $key = openssl_pkey_get_private($privateKeyPem);
        if ($key === false) {
            throw new \RuntimeException('私钥无法解析，请检查 PEM 文件');
        }
        if (!openssl_sign($payload, $sig, $key, OPENSSL_ALGO_SHA256)) {
            throw new \RuntimeException('签名失败');
        }
        return self::PREFIX . '.' . self::base64url($payload) . '.' . self::base64url($sig);
    }

    /**
     * 校验授权码。
     *
     * 签名有效但已过期时仍返回 license，便于调用方展示到期时间。
     *
     * @return array{license: ?array, error: ?string, expired: bool}
     */
    public static function verify(string $publicKeyPem, string $token, ?int $now = null): array
    {
        $invalid = static fn (string $msg): array => ['license' => null, 'error' => $msg, 'expired' => false];

        $parts = explode('.', trim($token));
        if (count($parts) !== 3 || $parts[0] !== self::PREFIX) {
            return $invalid('授权码格式不正确');
        }
        $payload = self::base64urlDecode($parts[1]);
        $sig = self::base64urlDecode($parts[2]);
        if ($payload === null || $sig === null || $payload === '' || $sig === '') {
            return $invalid('授权码格式不正确');
        }
        $pub = openssl_pkey_get_public($publicKeyPem);
        if ($pub === false) {
            return $invalid('验签公钥无法解析');
        }
        if (openssl_verify($payload, $sig, $pub, OPENSSL_ALGO_SHA256) !== 1) {
            return $invalid('授权码签名无效');
        }
        $license = json_decode($payload, true);
        if (!is_array($license)) {
            return $invalid('授权码格式不正确');
        }
        if (($license['product'] ?? '') !== self::PRODUCT) {
            return ['license' => $license, 'error' => '授权码不属于本产品', 'expired' => false];
        }
        $expires = $license['expiresAt'] ?? null;
        if ($expires !== null && $expires !== '') {
            $ts = strtotime((string) $expires);
            if ($ts === false) {
                // 无法解析的到期时间不能当作"永久"，否则等于放大权益
                return $invalid('授权码的到期时间无法解析');
            }
            if ($ts < ($now ?? time())) {
                return ['license' => $license, 'error' => '授权已过期', 'expired' => true];
            }
        }
        return ['license' => $license, 'error' => null, 'expired' => false];
    }

    /**
     * 取出授权码中的载荷（不校验签名，仅供服务端读取 id 等字段）。
     */
    public static function payload(string $token): ?array
    {
        $parts = explode('.', trim($token));
        if (count($parts) !== 3) {
            return null;
        }
        $raw = self::base64urlDecode($parts[1]);
        if ($raw === null || $raw === '') {
            return null;
        }
        $data = json_decode($raw, true);
        return is_array($data) ? $data : null;
    }

    /**
     * 生成 ECDSA P-256 密钥对。
     *
     * @return array{private: string, public: string}
     */
    public static function generateKeyPair(): array
    {
        $res = openssl_pkey_new([
            'private_key_type' => OPENSSL_KEYTYPE_EC,
            'curve_name'       => 'prime256v1',
        ]);
        if ($res === false) {
            throw new \RuntimeException('密钥生成失败：' . (openssl_error_string() ?: '当前 OpenSSL 不支持 P-256'));
        }
        $privatePem = '';
        if (!openssl_pkey_export($res, $privatePem)) {
            throw new \RuntimeException('私钥导出失败');
        }
        $details = openssl_pkey_get_details($res);
        if ($details === false) {
            throw new \RuntimeException('公钥导出失败');
        }
        return ['private' => $privatePem, 'public' => $details['key']];
    }
}
