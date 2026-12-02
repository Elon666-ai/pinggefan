-- 006: 独立团餐平台地基（outbox / Web 会话 / 团成员）
--
-- 说明：迁移器每次启动都会重放所有 .sql，故这里只用 CREATE TABLE IF NOT EXISTS。
-- chats 的加列与放宽约束在 db.go 的 addMissingColumns / relaxLegacyConstraints
-- 中以幂等方式处理（MySQL 不支持 ADD COLUMN IF NOT EXISTS）。

-- 团成员名单（钱包只反映"下过单的人"，这里补齐显式成员关系）
CREATE TABLE IF NOT EXISTS chat_members (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    role ENUM('leader','member') NOT NULL DEFAULT 'member',
    joined_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_chat_user (chat_id, user_id),
    KEY idx_member_user (user_id),
    FOREIGN KEY (chat_id) REFERENCES chats(id),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Web 会话（服务端可吊销；token 仅存哈希）
CREATE TABLE IF NOT EXISTS web_sessions (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    user_id BIGINT NOT NULL,
    token_hash CHAR(64) NOT NULL,
    active_chat_id BIGINT NULL COMMENT '当前选中的团',
    expires_at DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    ip VARCHAR(45),
    user_agent VARCHAR(255),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_session_token (token_hash),
    KEY idx_session_user (user_id),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 通知 outbox：所有对外投递统一落表，由 dispatcher 持久化重试
CREATE TABLE IF NOT EXISTS notifications (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    channel ENUM('telegram_chat','telegram_user','inapp') NOT NULL,
    target_id BIGINT NOT NULL COMMENT 'telegram chat_id / telegram user_id / users.id',
    kind VARCHAR(64) NOT NULL COMMENT 'order_owner / table_notice / refund / topup_confirmed …',
    ref_type VARCHAR(32) NULL COMMENT 'table / topup / bill',
    ref_id BIGINT NULL,
    payload TEXT NOT NULL,
    status ENUM('pending','sent','dead') NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    next_attempt_at DATETIME NOT NULL,
    last_error VARCHAR(255),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    sent_at DATETIME NULL,
    KEY idx_notify_pick (status, next_attempt_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
