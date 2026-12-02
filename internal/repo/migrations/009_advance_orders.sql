-- 009: 提前点餐（本周/下周工作日午餐）
--
-- 迁移器每次启动都会重放所有 .sql，故这里只用 CREATE TABLE IF NOT EXISTS。
-- dining_tables.serve_date 的加列与回填分别在 db.go 的 addMissingColumns 和
-- Open() 中幂等完成（MySQL 不支持 ADD COLUMN IF NOT EXISTS）。

-- 成员对「团 + 餐厅 + 团主」的自动下单授权
CREATE TABLE IF NOT EXISTS advance_authorizations (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    user_id BIGINT NOT NULL,
    chat_id BIGINT NOT NULL,
    leader_user_id BIGINT NOT NULL,
    restaurant_id BIGINT NOT NULL,
    status ENUM('active','revoked') NOT NULL DEFAULT 'active',
    authorized_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    revoked_at DATETIME NULL,
    UNIQUE KEY uk_adv_auth (user_id, chat_id, restaurant_id),
    KEY idx_adv_auth_match (chat_id, restaurant_id, status),
    FOREIGN KEY (user_id) REFERENCES users(id),
    FOREIGN KEY (chat_id) REFERENCES chats(id),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 一位成员在一周、一个团、一家餐厅下的一份提前点餐计划
CREATE TABLE IF NOT EXISTS advance_plans (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    user_id BIGINT NOT NULL,
    chat_id BIGINT NOT NULL,
    leader_user_id BIGINT NOT NULL,
    restaurant_id BIGINT NOT NULL,
    week_start DATE NOT NULL COMMENT '周一',
    status ENUM('active','cancelled') NOT NULL DEFAULT 'active',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_adv_plan (user_id, chat_id, restaurant_id, week_start),
    KEY idx_adv_plan_match (chat_id, restaurant_id, status),
    KEY idx_adv_plan_user_leader (user_id, leader_user_id, status),
    FOREIGN KEY (user_id) REFERENCES users(id),
    FOREIGN KEY (chat_id) REFERENCES chats(id),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 计划中的每一天，独立状态、独立落单
CREATE TABLE IF NOT EXISTS advance_days (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    plan_id BIGINT NOT NULL,
    serve_date DATE NOT NULL,
    status ENUM('pending','applied','skipped','failed','cancelled','expired')
        NOT NULL DEFAULT 'pending',
    applied_table_id BIGINT NULL,
    applied_at DATETIME NULL,
    fail_reason VARCHAR(255) NULL,
    UNIQUE KEY uk_adv_day (plan_id, serve_date),
    KEY idx_adv_day_match (serve_date, status),
    FOREIGN KEY (plan_id) REFERENCES advance_plans(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 每天点的菜品与份数；unit_price 仅用于页面展示，账单仍按实时菜价
CREATE TABLE IF NOT EXISTS advance_items (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    day_id BIGINT NOT NULL,
    menu_item_id BIGINT NOT NULL,
    quantity INT NOT NULL,
    unit_price DECIMAL(10,2) NOT NULL,
    UNIQUE KEY uk_adv_item (day_id, menu_item_id),
    FOREIGN KEY (day_id) REFERENCES advance_days(id),
    FOREIGN KEY (menu_item_id) REFERENCES menu_items(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
