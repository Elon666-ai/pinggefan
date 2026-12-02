-- 周盒饭：按星期供应的固定套餐（2荤1素+例汤），整份供应，不拆分点选
CREATE TABLE IF NOT EXISTS combo_menus (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    restaurant_id BIGINT NOT NULL,
    name VARCHAR(128) NOT NULL COMMENT '如「下周盒饭_0831」',
    week_start DATE NOT NULL COMMENT '该周起始日（周一），用于定位与去重',
    price DECIMAL(10,2) NOT NULL COMMENT '每份盒饭单价',
    unit VARCHAR(16) NOT NULL DEFAULT '份',
    note VARCHAR(255) COMMENT '如「2荤1素+例汤」',
    is_active TINYINT(1) NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uk_restaurant_week (restaurant_id, week_start),
    KEY idx_restaurant_active (restaurant_id, is_active),
    FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 每个工作日一条，记录当天的菜品组合
CREATE TABLE IF NOT EXISTS combo_days (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    combo_menu_id BIGINT NOT NULL,
    weekday TINYINT NOT NULL COMMENT '1=周一 … 7=周日',
    serve_date DATE NOT NULL COMMENT '该餐实际供应日期',
    dishes VARCHAR(512) NOT NULL COMMENT '菜品组合，如「湘味粉蒸肉 / 香干回锅肉 / 酸辣大白菜 / 荷包蛋丝瓜汤」',
    is_active TINYINT(1) NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE KEY uk_combo_weekday (combo_menu_id, weekday),
    KEY idx_serve_date (serve_date),
    FOREIGN KEY (combo_menu_id) REFERENCES combo_menus(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
