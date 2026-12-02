-- 团主收款账号：成员充值前需要知道往哪转账
CREATE TABLE IF NOT EXISTS payment_accounts (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    leader_user_id BIGINT NOT NULL,
    method ENUM('gcash','usdt','cash') NOT NULL,
    account VARCHAR(255) NOT NULL COMMENT 'Gcash 手机号 / USDT 地址 / 现金说明',
    account_name VARCHAR(128) COMMENT '账户姓名，Gcash 转账需核对',
    network VARCHAR(32) COMMENT 'USDT 网络，如 TRC20/ERC20，转错链会丢币',
    note VARCHAR(255),
    is_active TINYINT(1) NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_leader_method (leader_user_id, method),
    FOREIGN KEY (leader_user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
