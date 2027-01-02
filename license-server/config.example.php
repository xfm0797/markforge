<?php
declare(strict_types=1);

/**
 * 复制本文件为 config.php 后按需修改；config.php 含密钥信息，不要提交到版本库。
 */
return [
    // 管理接口令牌：签发 / 列表 / 吊销都需要 Authorization: Bearer <token>
    // 建议用 `openssl rand -hex 24` 生成；下面这个占位值会被服务端拒绝启动。
    'admin_token' => getenv('MF_LICENSE_ADMIN_TOKEN') ?: 'CHANGE_ME',

    // 签发私钥（ECDSA P-256 PEM）。生产环境用 `php bin/genkey.php` 生成后指向 private.pem；
    // 默认指向仓库内的开发密钥，只用于本地联调。
    'private_key_path' => __DIR__ . '/dev/private.pem',

    // SQLite 数据文件，所在目录需要 PHP 进程可写
    'db_path' => __DIR__ . '/storage/licenses.sqlite',

    // 对外访问地址（会写进授权码，客户端用它做在线吊销校验）
    // 留空则按当前请求的 Host 自动推断
    'public_url' => getenv('MF_LICENSE_PUBLIC_URL') ?: '',
];
