<?php
declare(strict_types=1);

/**
 * 复制本文件为 config.php 后按需修改；config.php 含密钥信息，不要提交到版本库。
 */
return [
    // 管理接口令牌：签发 / 列表 / 吊销都需要 Authorization: Bearer <token>
    // 建议用 `openssl rand -hex 24` 生成；下面这个占位值会被服务端拒绝启动。
    'admin_token' => getenv('MF_LICENSE_ADMIN_TOKEN') ?: 'CHANGE_ME',

    // 签发私钥（ECDSA P-256 PEM）。仓库不携带私钥，请先执行
    // `php bin/genkey.php keys` 生成，公钥替换到客户端 internal/license/keys.go。
    'private_key_path' => __DIR__ . '/keys/private.pem',

    // SQLite 数据文件，所在目录需要 PHP 进程可写
    'db_path' => __DIR__ . '/storage/licenses.sqlite',

    // 对外访问地址（会写进授权码，客户端用它做在线吊销校验）
    // 留空则按当前请求的 Host 自动推断
    'public_url' => getenv('MF_LICENSE_PUBLIC_URL') ?: '',
];
