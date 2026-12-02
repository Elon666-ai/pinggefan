-- 011: 每日菜品菜单（按餐馆 + 星期 + 餐别 + 菜码）
--
-- 迁移器每次启动都会重放所有 .sql，故这里只用 CREATE TABLE IF NOT EXISTS。
-- dining_tables.meal_type 的加列在 db.go 的 addMissingColumns 中幂等处理。

CREATE TABLE IF NOT EXISTS daily_menu_options (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    restaurant_id BIGINT NOT NULL,
    weekday TINYINT NOT NULL COMMENT '1=周一 … 7=周日',
    meal ENUM('lunch','dinner') NOT NULL,
    code VARCHAR(8) NOT NULL,
    name VARCHAR(128) NOT NULL,
    kind ENUM('meat','veg') NOT NULL COMMENT 'meat=荤, veg=素',
    UNIQUE KEY uk_daily_option (restaurant_id, weekday, meal, code),
    KEY idx_daily_menu (restaurant_id, weekday, meal),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
