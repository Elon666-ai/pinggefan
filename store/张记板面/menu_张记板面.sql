-- 张记板面 菜单导入（由 store/张记板面/张记板面-menu.md 生成）
-- 用法：mysql -u<user> -p <dbname> < menu_张记板面.sql
SET NAMES utf8mb4;
START TRANSACTION;

INSERT INTO users (telegram_user_id, display_name)
SELECT 762360862, '平台管理员'
WHERE NOT EXISTS (SELECT 1 FROM users WHERE telegram_user_id = 762360862);
SET @admin_id = (SELECT id FROM users WHERE telegram_user_id = 762360862);

INSERT INTO restaurants (name, status, created_by, address)
SELECT '张记板面', 'unclaimed', @admin_id, '1902 J. Gabriel, Parañaque, Kalakhang Maynila'
WHERE NOT EXISTS (SELECT 1 FROM restaurants WHERE name = '张记板面');
SET @rid = (SELECT id FROM restaurants WHERE name = '张记板面');

-- 仅在还没有菜单时导入，避免重复执行造成重复菜品
INSERT INTO menu_items (restaurant_id, seq, name, price, unit)
SELECT @rid, ord, name, price, unit FROM (
  SELECT 1 AS ord, '牛肉板面【辣】' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 2 AS ord, '牛肉板面【不辣】' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 3 AS ord, '油泼面' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 4 AS ord, '杂酱面' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 5 AS ord, '羊肉饸饹面' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 6 AS ord, '羊肉粉' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 7 AS ord, '红烧牛肉面' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 8 AS ord, '红烧牛肉粉' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 9 AS ord, '安徽大肉面' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 10 AS ord, '鸡公煲[小] 送1米饭' AS name, 480 AS price, '份' AS unit
  UNION ALL SELECT 11 AS ord, '鸡公煲[中] 送2米饭' AS name, 680 AS price, '份' AS unit
  UNION ALL SELECT 12 AS ord, '鸡公煲[大] 送3米饭' AS name, 1280 AS price, '份' AS unit
  UNION ALL SELECT 13 AS ord, '鸡蛋' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 14 AS ord, '香肠' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 15 AS ord, '蟹排' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 16 AS ord, '豆泡' AS name, 40 AS price, '份' AS unit
  UNION ALL SELECT 17 AS ord, '煎蛋' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 18 AS ord, '豆皮' AS name, 40 AS price, '份' AS unit
  UNION ALL SELECT 19 AS ord, '鱼丸' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 20 AS ord, '牛肉丸' AS name, 70 AS price, '份' AS unit
  UNION ALL SELECT 21 AS ord, '加面条' AS name, 100 AS price, '份' AS unit
  UNION ALL SELECT 22 AS ord, '加青菜' AS name, 100 AS price, '份' AS unit
  UNION ALL SELECT 23 AS ord, '加牛肉' AS name, 150 AS price, '份' AS unit
  UNION ALL SELECT 24 AS ord, '加羊肉' AS name, 150 AS price, '份' AS unit
  UNION ALL SELECT 25 AS ord, '鹌鹑蛋' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 26 AS ord, '金针菇' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 27 AS ord, '炸香肠' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 28 AS ord, '骨肉相连' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 29 AS ord, '川香鸡柳' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 30 AS ord, '炸鱼豆腐' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 31 AS ord, '炸年糕' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 32 AS ord, '猪手' AS name, 580 AS price, '份' AS unit
  UNION ALL SELECT 33 AS ord, '猪肘' AS name, 1200 AS price, '份' AS unit
  UNION ALL SELECT 34 AS ord, '飘香一手串鸡肉' AS name, 180 AS price, '份' AS unit
  UNION ALL SELECT 35 AS ord, '飘香一手串猪肉' AS name, 200 AS price, '份' AS unit
  UNION ALL SELECT 36 AS ord, '飘香一手串牛肉' AS name, 250 AS price, '份' AS unit
  UNION ALL SELECT 37 AS ord, '千张菜卷一串' AS name, 60 AS price, '份' AS unit
  UNION ALL SELECT 38 AS ord, '羊肉串' AS name, 70 AS price, '份' AS unit
  UNION ALL SELECT 39 AS ord, '牛肉串' AS name, 70 AS price, '份' AS unit
  UNION ALL SELECT 40 AS ord, '五花肉' AS name, 70 AS price, '份' AS unit
  UNION ALL SELECT 41 AS ord, '面筋' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 42 AS ord, '鸡肉香肠' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 43 AS ord, '台湾烤肠' AS name, 80 AS price, '份' AS unit
  UNION ALL SELECT 44 AS ord, '黄金全翅' AS name, 120 AS price, '份' AS unit
  UNION ALL SELECT 45 AS ord, '红油土豆片' AS name, 220 AS price, '份' AS unit
  UNION ALL SELECT 46 AS ord, '红油金针菇' AS name, 220 AS price, '份' AS unit
  UNION ALL SELECT 47 AS ord, '红油罗非鱼' AS name, 320 AS price, '份' AS unit
) t
WHERE NOT EXISTS (SELECT 1 FROM menu_items WHERE restaurant_id = @rid);

SELECT @rid AS restaurant_id, COUNT(*) AS total_items, MIN(seq) AS min_seq, MAX(seq) AS max_seq
FROM menu_items WHERE restaurant_id = @rid;
COMMIT;
