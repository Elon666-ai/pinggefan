-- 010: 用户 API Token（外部点餐 API 凭证）
--
-- 迁移器每次启动都会重放所有 .sql，故这里只用 CREATE TABLE IF NOT EXISTS。
-- 每个用户只保留一个 Token；更新即覆盖，删除即删除该行。

CREATE TABLE IF NOT EXISTS user_api_tokens (
    user_id BIGINT PRIMARY KEY,
    token VARCHAR(80) NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    last_used_at DATETIME NULL,
    UNIQUE KEY uk_user_api_token (token),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
