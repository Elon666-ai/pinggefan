-- 007: 加入申请
--
-- 团员从"正在团餐的餐桌"申请加入该团，由团主同意后成为成员（chat_members）
-- 即可点餐。邀请码流程保留为另一条入口。
CREATE TABLE IF NOT EXISTS join_requests (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    chat_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    message VARCHAR(255),
    status ENUM('pending','approved','rejected') NOT NULL DEFAULT 'pending',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    decided_at DATETIME NULL,
    decided_by BIGINT NULL,
    UNIQUE KEY uk_chat_user (chat_id, user_id),
    KEY idx_chat_status (chat_id, status),
    FOREIGN KEY (chat_id) REFERENCES chats(id),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
