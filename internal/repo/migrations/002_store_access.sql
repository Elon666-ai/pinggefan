-- 店主临时菜单编辑入口：管理员生成 token + 密码，8 小时有效
CREATE TABLE IF NOT EXISTS store_access_tokens (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    restaurant_id BIGINT NOT NULL,
    token CHAR(43) NOT NULL COMMENT 'base64url(32字节随机)，链接即凭证',
    created_by BIGINT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at DATETIME NOT NULL,
    revoked_at DATETIME NULL,
    last_used_at DATETIME NULL,
    use_count INT NOT NULL DEFAULT 0,
    UNIQUE KEY uk_token (token),
    KEY idx_restaurant (restaurant_id),
    KEY idx_expires (expires_at),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id),
    FOREIGN KEY (created_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 菜单变更审计：临时链接下的改动无 Telegram 身份，需独立留痕
CREATE TABLE IF NOT EXISTS menu_audit_logs (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    restaurant_id BIGINT NOT NULL,
    menu_item_id BIGINT NULL,
    action VARCHAR(32) NOT NULL COMMENT 'create/update/deactivate/reactivate',
    detail VARCHAR(512),
    actor VARCHAR(64) NOT NULL COMMENT 'token:<id> 或 telegram:<user_id>',
    ip VARCHAR(64),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_restaurant_time (restaurant_id, created_at),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
