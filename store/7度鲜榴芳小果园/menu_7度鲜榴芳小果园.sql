-- 7度鲜榴芳小果园 菜单导入（适配 dishbot 现行 schema，可重复执行）
-- 菜品：榴莲盒 240 / 盒，共 1 条
--
-- 幂等性：菜品按 (restaurant_id, name) 去重，重复执行只更新价格/单位，不会重复插入。
-- 用法：mysql -udishbot -p dishbot < menu_7度鲜榴芳小果园.sql

SET NAMES utf8mb4;
START TRANSACTION;

-- 1) 平台管理员（幂等）
INSERT INTO users (telegram_user_id, display_name)
SELECT 762360862, 'ethan'
WHERE NOT EXISTS (SELECT 1 FROM users WHERE telegram_user_id = 762360862);

SET @admin_id = (SELECT id FROM users WHERE telegram_user_id = 762360862);

-- 2) 餐馆「7度鲜榴芳小果园」（幂等）
INSERT INTO restaurants (name, status, created_by)
SELECT '7度鲜榴芳小果园', 'unclaimed', @admin_id
WHERE NOT EXISTS (SELECT 1 FROM restaurants WHERE name = '7度鲜榴芳小果园');

SET @rid = (SELECT id FROM restaurants WHERE name = '7度鲜榴芳小果园');

-- 3) 临时表承载菜单数据
DROP TEMPORARY TABLE IF EXISTS tmp_menu;
CREATE TEMPORARY TABLE tmp_menu (
  ord INT PRIMARY KEY,
  name VARCHAR(128) NOT NULL,
  price DECIMAL(10,2) NOT NULL,
  unit VARCHAR(16) NOT NULL
) ENGINE=Memory DEFAULT CHARSET=utf8mb4;

INSERT INTO tmp_menu (ord, name, price, unit) VALUES
(1, '榴莲盒', 240.00, '盒');

-- 4) 幂等写入：按 (restaurant_id, name) 判断
--    已存在则更新价格/单位并重新启用，不存在则插入并接续 seq
SET @next_seq = IFNULL((SELECT MAX(seq) FROM menu_items WHERE restaurant_id = @rid), 0);

-- 4a) 更新已存在的同名菜品
UPDATE menu_items mi
JOIN tmp_menu t ON t.name = mi.name
SET mi.price = t.price,
    mi.unit  = t.unit,
    mi.is_active = 1
WHERE mi.restaurant_id = @rid;

-- 4b) 插入新增菜品，seq 从当前最大值往后接续
INSERT INTO menu_items (restaurant_id, seq, name, price, unit, is_active)
SELECT @rid, @next_seq := @next_seq + 1, t.name, t.price, t.unit, 1
FROM (SELECT * FROM tmp_menu ORDER BY ord) t
WHERE NOT EXISTS (
    SELECT 1 FROM menu_items mi
    WHERE mi.restaurant_id = @rid AND mi.name = t.name
);

DROP TEMPORARY TABLE tmp_menu;

COMMIT;

-- 5) 校验
SELECT
    @rid                 AS restaurant_id,
    COUNT(*)             AS total_items,
    COUNT(DISTINCT name) AS distinct_names,
    MIN(seq)             AS min_seq,
    MAX(seq)             AS max_seq,
    MIN(price)           AS min_price,
    MAX(price)           AS max_price
FROM menu_items
WHERE restaurant_id = @rid AND is_active = 1;
