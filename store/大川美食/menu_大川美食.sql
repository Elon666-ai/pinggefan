-- 大川美食 每日菜单导入（由 store/大川美食/menu.md 生成）
-- 用法：mysql -u<user> -p <dbname> < menu_大川美食.sql
SET NAMES utf8mb4;
START TRANSACTION;

INSERT INTO users (telegram_user_id, display_name)
SELECT 762360862, '平台管理员'
WHERE NOT EXISTS (SELECT 1 FROM users WHERE telegram_user_id = 762360862);
SET @admin_id = (SELECT id FROM users WHERE telegram_user_id = 762360862);

INSERT INTO restaurants (name, status, created_by)
SELECT '大川美食', 'unclaimed', @admin_id
WHERE NOT EXISTS (SELECT 1 FROM restaurants WHERE name = '大川美食');
SET @rid = (SELECT id FROM restaurants WHERE name = '大川美食');

-- 三个套餐规格
INSERT INTO menu_items (restaurant_id, seq, name, price, unit)
SELECT @rid, 1, '两荤一素', 230, '份'
WHERE NOT EXISTS (SELECT 1 FROM menu_items WHERE restaurant_id = @rid AND name = '两荤一素');
INSERT INTO menu_items (restaurant_id, seq, name, price, unit)
SELECT @rid, 2, '两荤两素', 260, '份'
WHERE NOT EXISTS (SELECT 1 FROM menu_items WHERE restaurant_id = @rid AND name = '两荤两素');
INSERT INTO menu_items (restaurant_id, seq, name, price, unit)
SELECT @rid, 3, '三荤一素', 290, '份'
WHERE NOT EXISTS (SELECT 1 FROM menu_items WHERE restaurant_id = @rid AND name = '三荤一素');

-- 每日菜码（午餐/晚餐）
INSERT INTO daily_menu_options (restaurant_id, weekday, meal, code, name, kind) VALUES
  (@rid, 1, 'lunch', 'A', '红烧鱼块', 'meat'),
  (@rid, 1, 'lunch', 'B', '土豆烧鸡', 'meat'),
  (@rid, 1, 'lunch', 'C', '麻婆豆腐', 'veg'),
  (@rid, 1, 'lunch', 'D', '小白菜', 'veg'),
  (@rid, 1, 'lunch', 'E', '鱼香肉丝', 'meat'),
  (@rid, 1, 'lunch', 'F', '冬瓜红烧肉', 'meat'),
  (@rid, 2, 'lunch', 'A', '口味猪脚', 'meat'),
  (@rid, 2, 'lunch', 'B', '芹菜香干', 'veg'),
  (@rid, 2, 'lunch', 'C', '西红柿炒蛋', 'veg'),
  (@rid, 2, 'lunch', 'D', '麻辣肠条', 'meat'),
  (@rid, 2, 'lunch', 'E', '花菜炒肉', 'meat'),
  (@rid, 2, 'lunch', 'F', '萝卜丁炒牛肉', 'meat'),
  (@rid, 2, 'lunch', 'G', '素炒西葫芦', 'veg'),
  (@rid, 3, 'lunch', 'A', '土豆牛腩', 'meat'),
  (@rid, 3, 'lunch', 'B', '家常豆腐', 'veg'),
  (@rid, 3, 'lunch', 'C', '酸辣鸡杂', 'meat'),
  (@rid, 3, 'lunch', 'D', '油豆腐焖肉', 'meat'),
  (@rid, 3, 'lunch', 'E', '长豆角肉沫', 'meat'),
  (@rid, 3, 'lunch', 'F', '苦瓜炒肥肠', 'meat'),
  (@rid, 3, 'lunch', 'G', '素炒冬瓜片', 'veg'),
  (@rid, 4, 'lunch', 'A', '红烧排骨', 'meat'),
  (@rid, 4, 'lunch', 'B', '四季豆炒肉', 'meat'),
  (@rid, 4, 'lunch', 'C', '鱼香茄子', 'veg'),
  (@rid, 4, 'lunch', 'D', '醋溜豆丝', 'veg'),
  (@rid, 4, 'lunch', 'E', '鸭血焖鸡杂', 'meat'),
  (@rid, 4, 'lunch', 'F', '煎豆腐', 'veg'),
  (@rid, 5, 'lunch', 'A', '黄瓜溜猪肝', 'meat'),
  (@rid, 5, 'lunch', 'B', '金钱蛋', 'meat'),
  (@rid, 5, 'lunch', 'C', '海鲜茄子', 'veg'),
  (@rid, 5, 'lunch', 'D', '花菜烧牛腩', 'meat'),
  (@rid, 5, 'lunch', 'E', '黄焖鸡', 'meat'),
  (@rid, 5, 'lunch', 'F', '酸豆角肉末', 'meat'),
  (@rid, 5, 'lunch', 'G', '韭菜炒绿豆芽', 'veg'),
  (@rid, 6, 'lunch', 'A', '小炒猪头肉', 'meat'),
  (@rid, 6, 'lunch', 'B', '青瓜火腿', 'meat'),
  (@rid, 6, 'lunch', 'C', '酱汁花菜', 'veg'),
  (@rid, 6, 'lunch', 'D', '农家一碗香', 'meat'),
  (@rid, 6, 'lunch', 'E', '麻婆豆腐', 'veg'),
  (@rid, 6, 'lunch', 'F', '孜然鱼块', 'meat'),
  (@rid, 6, 'lunch', 'G', '煨南瓜', 'veg'),
  (@rid, 7, 'lunch', 'A', '孜然牛肉', 'meat'),
  (@rid, 7, 'lunch', 'B', '糖醋肉片', 'meat'),
  (@rid, 7, 'lunch', 'C', '茄子豆角', 'veg'),
  (@rid, 7, 'lunch', 'D', '豆汁冬瓜片', 'veg'),
  (@rid, 7, 'lunch', 'E', '黄豆焖猪脚', 'meat'),
  (@rid, 7, 'lunch', 'F', '大白菜烧肉', 'meat'),
  (@rid, 7, 'lunch', 'G', '空心菜梗炒蛋', 'veg'),
  (@rid, 1, 'dinner', 'A', '黄瓜溜猪肝', 'meat'),
  (@rid, 1, 'dinner', 'B', '金钱蛋', 'meat'),
  (@rid, 1, 'dinner', 'C', '海鲜茄子', 'veg'),
  (@rid, 1, 'dinner', 'D', '花菜烧牛腩', 'meat'),
  (@rid, 1, 'dinner', 'E', '黄焖鸡', 'meat'),
  (@rid, 1, 'dinner', 'F', '酸豆角肉末', 'meat'),
  (@rid, 1, 'dinner', 'G', '韭菜炒绿豆芽', 'veg'),
  (@rid, 2, 'dinner', 'A', '孜然牛肉', 'meat'),
  (@rid, 2, 'dinner', 'B', '糖醋肉片', 'meat'),
  (@rid, 2, 'dinner', 'C', '茄子豆角', 'veg'),
  (@rid, 2, 'dinner', 'D', '素炒冬瓜片', 'veg'),
  (@rid, 2, 'dinner', 'E', '黄豆焖猪脚', 'meat'),
  (@rid, 2, 'dinner', 'F', '大白菜烧肉', 'meat'),
  (@rid, 2, 'dinner', 'G', '红萝卜炒蛋', 'veg'),
  (@rid, 3, 'dinner', 'A', '小炒猪头肉', 'meat'),
  (@rid, 3, 'dinner', 'B', '青瓜火腿', 'meat'),
  (@rid, 3, 'dinner', 'C', '酱汁花菜', 'veg'),
  (@rid, 3, 'dinner', 'D', '素炒西洋菜', 'veg'),
  (@rid, 3, 'dinner', 'E', '农家一碗香', 'meat'),
  (@rid, 3, 'dinner', 'F', '麻婆豆腐', 'veg'),
  (@rid, 3, 'dinner', 'G', '冬瓜烧排骨', 'meat'),
  (@rid, 4, 'dinner', 'A', '孜然鱼块', 'meat'),
  (@rid, 4, 'dinner', 'B', '土豆烧鸡', 'meat'),
  (@rid, 4, 'dinner', 'C', '麻婆豆腐', 'veg'),
  (@rid, 4, 'dinner', 'D', '上海青', 'veg'),
  (@rid, 4, 'dinner', 'E', '鱼香肉丝', 'meat'),
  (@rid, 4, 'dinner', 'F', '冬瓜红烧肉', 'meat'),
  (@rid, 4, 'dinner', 'G', '红烧茄子', 'veg'),
  (@rid, 5, 'dinner', 'A', '口味猪脚', 'meat'),
  (@rid, 5, 'dinner', 'B', '芹菜香干', 'veg'),
  (@rid, 5, 'dinner', 'C', '西红柿炒蛋', 'veg'),
  (@rid, 5, 'dinner', 'D', '麻辣肠条', 'meat'),
  (@rid, 5, 'dinner', 'E', '花菜炒肉', 'meat'),
  (@rid, 5, 'dinner', 'F', '佛手瓜烧荷包蛋', 'meat'),
  (@rid, 5, 'dinner', 'G', '素炒西葫芦', 'veg'),
  (@rid, 6, 'dinner', 'A', '土豆牛腩', 'meat'),
  (@rid, 6, 'dinner', 'B', '家常豆腐', 'veg'),
  (@rid, 6, 'dinner', 'C', '酸辣鸡杂', 'meat'),
  (@rid, 6, 'dinner', 'D', '醋溜大白菜', 'veg'),
  (@rid, 6, 'dinner', 'E', '油豆腐焖肉', 'meat'),
  (@rid, 6, 'dinner', 'F', '长豆角肉沫', 'meat'),
  (@rid, 6, 'dinner', 'G', '苦瓜炒肥肠', 'meat'),
  (@rid, 7, 'dinner', 'A', '红烧排骨', 'meat'),
  (@rid, 7, 'dinner', 'B', '四季豆炒肉', 'meat'),
  (@rid, 7, 'dinner', 'C', '鱼香茄子', 'veg'),
  (@rid, 7, 'dinner', 'D', '醋溜豆丝', 'veg'),
  (@rid, 7, 'dinner', 'E', '鸭血焖鸡杂', 'meat'),
  (@rid, 7, 'dinner', 'F', '蒜蓉鸡尾虾', 'meat'),
  (@rid, 7, 'dinner', 'G', '煎豆腐', 'veg')
ON DUPLICATE KEY UPDATE name = VALUES(name), kind = VALUES(kind);

SELECT @rid AS restaurant_id,
  (SELECT COUNT(*) FROM menu_items WHERE restaurant_id = @rid) AS menu_items,
  (SELECT COUNT(*) FROM daily_menu_options WHERE restaurant_id = @rid) AS daily_options;
COMMIT;
