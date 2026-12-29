<?php
declare(strict_types=1);

namespace MarkForge;

use PDO;
use RuntimeException;

/**
 * 授权记录的 SQLite 存储。
 *
 * 单文件数据库，适合单实例部署；数据目录需要可写。
 */
final class Store
{
    private PDO $pdo;

    public function __construct(string $dbPath)
    {
        $dir = dirname($dbPath);
        if (!is_dir($dir) && !@mkdir($dir, 0770, true) && !is_dir($dir)) {
            throw new RuntimeException('无法创建数据目录: ' . $dir);
        }
        $this->pdo = new PDO('sqlite:' . $dbPath, null, null, [
            PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
            PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_ASSOC,
        ]);
        $this->pdo->exec('PRAGMA journal_mode = WAL');
        $this->pdo->exec('PRAGMA busy_timeout = 5000');
        $this->pdo->exec(<<<SQL
            CREATE TABLE IF NOT EXISTS licenses (
                id         TEXT PRIMARY KEY,
                token      TEXT NOT NULL,
                payload    TEXT NOT NULL,
                issued_to  TEXT NOT NULL DEFAULT '',
                edition    TEXT NOT NULL DEFAULT '',
                revoked    INTEGER NOT NULL DEFAULT 0,
                revoked_at TEXT,
                created_at TEXT NOT NULL
            )
        SQL);
        // 列表按签发时间倒序，加索引避免记录变多后全表扫描
        $this->pdo->exec('CREATE INDEX IF NOT EXISTS idx_licenses_created ON licenses (created_at DESC)');
    }

    public function save(array $license, string $token): array
    {
        $now = gmdate('Y-m-d\TH:i:s\Z');
        $stmt = $this->pdo->prepare(
            'INSERT INTO licenses (id, token, payload, issued_to, edition, created_at)
             VALUES (:id, :token, :payload, :issued_to, :edition, :created_at)'
        );
        $stmt->execute([
            ':id'         => (string) $license['id'],
            ':token'      => $token,
            ':payload'    => json_encode($license, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE),
            ':issued_to'  => (string) ($license['issuedTo'] ?? ''),
            ':edition'    => (string) ($license['edition'] ?? ''),
            ':created_at' => $now,
        ]);
        return $this->get((string) $license['id']);
    }

    /** @return list<array> 按签发时间倒序，最多返回 $limit 条 */
    public function all(int $limit = 200): array
    {
        $limit = max(1, min($limit, 500));
        $rows = $this->pdo->query(
            'SELECT * FROM licenses ORDER BY created_at DESC, id DESC LIMIT ' . $limit
        )->fetchAll();
        return array_map([$this, 'toRecord'], $rows);
    }

    public function get(string $id): ?array
    {
        $stmt = $this->pdo->prepare('SELECT * FROM licenses WHERE id = :id');
        $stmt->execute([':id' => $id]);
        $row = $stmt->fetch();
        return $row === false ? null : $this->toRecord($row);
    }

    public function setRevoked(string $id, bool $revoked): ?array
    {
        $stmt = $this->pdo->prepare(
            'UPDATE licenses SET revoked = :revoked, revoked_at = :at WHERE id = :id'
        );
        $stmt->execute([
            ':revoked' => $revoked ? 1 : 0,
            ':at'      => $revoked ? gmdate('Y-m-d\TH:i:s\Z') : null,
            ':id'      => $id,
        ]);
        return $this->get($id);
    }

    /** 记录结构与 Go 侧 licenseserver.Record 一致 */
    private function toRecord(array $row): array
    {
        $payload = json_decode((string) $row['payload'], true) ?: [];
        return [
            'license'   => $payload,
            'key'       => (string) $row['token'],
            'revoked'   => (bool) $row['revoked'],
            'createdAt' => (string) $row['created_at'],
            'revokedAt' => $row['revoked_at'] ?? null,
        ];
    }
}
