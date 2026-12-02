CREATE TABLE IF NOT EXISTS users (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    telegram_user_id BIGINT NOT NULL UNIQUE,
    telegram_chat_id BIGINT NULL COMMENT '私聊 chat id，用于主动推送',
    display_name VARCHAR(128),
    phone VARCHAR(32),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS roles (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    user_id BIGINT NOT NULL,
    role ENUM('platform_admin','shop_owner','leader') NOT NULL,
    status ENUM('active','revoked') NOT NULL DEFAULT 'active',
    granted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_user_role (user_id, role),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS leader_templates (
    leader_user_id BIGINT PRIMARY KEY,
    delivery_address VARCHAR(255),
    delivery_time VARCHAR(64),
    contact_name VARCHAR(64),
    contact_phone VARCHAR(32),
    contact_time VARCHAR(64),
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    FOREIGN KEY (leader_user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS restaurants (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    name VARCHAR(128) NOT NULL,
    status ENUM('unclaimed','claimed','disabled') NOT NULL DEFAULT 'unclaimed',
    owner_user_id BIGINT NULL,
    claim_token VARCHAR(64) NULL,
    address VARCHAR(255),
    phone VARCHAR(32),
    created_by BIGINT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_claim_token (claim_token),
    FOREIGN KEY (owner_user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS menu_items (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    restaurant_id BIGINT NOT NULL,
    seq INT NOT NULL,
    name VARCHAR(128) NOT NULL,
    price DECIMAL(10,2) NOT NULL,
    unit VARCHAR(16) NOT NULL DEFAULT '份',
    is_active TINYINT(1) NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_restaurant_active (restaurant_id, is_active),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS chats (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    telegram_chat_id BIGINT NOT NULL UNIQUE,
    title VARCHAR(255),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS dining_tables (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    name VARCHAR(128) NOT NULL,
    chat_id BIGINT NOT NULL,
    leader_user_id BIGINT NOT NULL,
    restaurant_id BIGINT NOT NULL,
    min_quantity INT NOT NULL,
    deadline DATETIME NOT NULL,
    delivery_address VARCHAR(255),
    delivery_time VARCHAR(64),
    contact_name VARCHAR(64),
    contact_phone VARCHAR(32),
    contact_time VARCHAR(64),
    status ENUM('open','succeeded','failed','order_sent','organizer_paid','settled','cancelled') NOT NULL DEFAULT 'open',
    total_quantity INT NOT NULL DEFAULT 0,
    opened_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    closed_at DATETIME NULL,
    order_sent_at DATETIME NULL,
    organizer_paid_at DATETIME NULL,
    settled_at DATETIME NULL,
    cancelled_at DATETIME NULL,
    KEY idx_status_deadline (status, deadline),
    KEY idx_chat_status (chat_id, status),
    KEY idx_leader (leader_user_id),
    FOREIGN KEY (chat_id) REFERENCES chats(id),
    FOREIGN KEY (leader_user_id) REFERENCES users(id),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS table_items (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    table_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    menu_item_id BIGINT NOT NULL,
    quantity INT NOT NULL,
    note VARCHAR(255),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_table_user_item (table_id, user_id, menu_item_id),
    FOREIGN KEY (table_id) REFERENCES dining_tables(id),
    FOREIGN KEY (user_id) REFERENCES users(id),
    FOREIGN KEY (menu_item_id) REFERENCES menu_items(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS wallets (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    leader_user_id BIGINT NOT NULL,
    member_user_id BIGINT NOT NULL,
    balance DECIMAL(10,2) NOT NULL DEFAULT 0 COMMENT '允许为负数（透支）',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_leader_member (leader_user_id, member_user_id),
    FOREIGN KEY (leader_user_id) REFERENCES users(id),
    FOREIGN KEY (member_user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS wallet_transactions (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    wallet_id BIGINT NOT NULL,
    type ENUM('topup','consume','refund','adjust') NOT NULL,
    amount DECIMAL(10,2) NOT NULL COMMENT '正数增加余额，负数减少余额',
    balance_before DECIMAL(10,2) NOT NULL,
    balance_after DECIMAL(10,2) NOT NULL,
    ref_type ENUM('topup_request','table_bill','manual') NOT NULL,
    ref_id BIGINT NULL,
    operator_user_id BIGINT NOT NULL,
    note VARCHAR(255),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_wallet_time (wallet_id, created_at),
    FOREIGN KEY (wallet_id) REFERENCES wallets(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS table_bills (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    table_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    amount DECIMAL(10,2) NOT NULL,
    status ENUM('unpaid','paid','waived') NOT NULL DEFAULT 'unpaid',
    paid_at DATETIME NULL,
    transaction_id BIGINT NULL COMMENT '扣款对应的流水',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_table_user (table_id, user_id),
    FOREIGN KEY (table_id) REFERENCES dining_tables(id),
    FOREIGN KEY (user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS topup_requests (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    wallet_id BIGINT NOT NULL,
    method ENUM('gcash','usdt','cash') NOT NULL,
    amount DECIMAL(10,2) NOT NULL,
    photo_file_id VARCHAR(255),
    note VARCHAR(255),
    submitted_by BIGINT NOT NULL,
    submitted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status ENUM('pending','confirmed','rejected') NOT NULL DEFAULT 'pending',
    confirmed_by BIGINT NULL,
    confirmed_at DATETIME NULL,
    reject_reason VARCHAR(255),
    KEY idx_wallet_status (wallet_id, status),
    FOREIGN KEY (wallet_id) REFERENCES wallets(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS restaurant_orders (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    table_id BIGINT NOT NULL,
    restaurant_id BIGINT NOT NULL,
    summary_text TEXT NOT NULL,
    total_amount DECIMAL(10,2) NOT NULL,
    sent_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_restaurant (restaurant_id),
    FOREIGN KEY (table_id) REFERENCES dining_tables(id),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
