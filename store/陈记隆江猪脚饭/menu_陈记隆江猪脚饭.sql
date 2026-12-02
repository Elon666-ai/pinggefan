-- 陈记.隆江猪脚饭 菜单导入（由 store/陈记隆江猪脚饭/menu01.md 生成）
-- 用法：mysql -u<user> -p <dbname> < menu_陈记隆江猪脚饭.sql
SET NAMES utf8mb4;
START TRANSACTION;

INSERT INTO users (telegram_user_id, display_name)
SELECT 762360862, '平台管理员'
WHERE NOT EXISTS (SELECT 1 FROM users WHERE telegram_user_id = 762360862);
SET @admin_id = (SELECT id FROM users WHERE telegram_user_id = 762360862);

INSERT INTO restaurants (name, status, created_by, order_contact)
SELECT '陈记.隆江猪脚饭', 'unclaimed', @admin_id, '@zjf688'
WHERE NOT EXISTS (SELECT 1 FROM restaurants WHERE name = '陈记.隆江猪脚饭');
SET @rid = (SELECT id FROM restaurants WHERE name = '陈记.隆江猪脚饭');
UPDATE restaurants SET order_contact = '@zjf688' WHERE id = @rid;

-- 仅在还没有菜单时导入，避免重复执行造成重复菜品
INSERT INTO menu_items (restaurant_id, seq, name, price, unit)
SELECT @rid, ord, name, price, unit FROM (
  SELECT 1 AS ord, '隆江猪脚拼肉卷卷' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 2 AS ord, '隆江猪脚拼叉烧饭' AS name, 340 AS price, '份' AS unit
  UNION ALL SELECT 3 AS ord, '猪手拼卤蛋饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 4 AS ord, '猪耳拼叉烧饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 5 AS ord, '猪舌头拼叉烧饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 6 AS ord, '猪舌头拼猪耳饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 7 AS ord, '猪大肠拼叉烧饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 8 AS ord, '猪大肠酸菜饭' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 9 AS ord, '卤五花肉拼肉卷饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 10 AS ord, '白切鸡拼叉烧饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 11 AS ord, '叉烧拼荷包蛋饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 12 AS ord, '潮方式叉烧饭' AS name, 320 AS price, '份' AS unit
  UNION ALL SELECT 13 AS ord, '白切鸡饭' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 14 AS ord, '卤鸡腿饭' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 15 AS ord, '卤五花肉饭' AS name, 320 AS price, '份' AS unit
  UNION ALL SELECT 16 AS ord, '肉卷饭' AS name, 320 AS price, '份' AS unit
  UNION ALL SELECT 17 AS ord, '手撕鸡肉饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 18 AS ord, '广式牛腩饭' AS name, 340 AS price, '份' AS unit
  UNION ALL SELECT 19 AS ord, '隆江猪脚拼猪耳饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 20 AS ord, '隆江猪脚拼猪舌饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 21 AS ord, '隆江猪脚饭拼卤鸡腿饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 22 AS ord, '隆江猪脚拼大肠饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 23 AS ord, '隆江猪脚拼五花肉饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 24 AS ord, '隆江猪脚拼白切鸡饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 25 AS ord, '隆江猪脚拼牛腩饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 26 AS ord, '纯猪脚饭' AS name, 380 AS price, '份' AS unit
  UNION ALL SELECT 27 AS ord, '手撕鸡拼猪脚饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 28 AS ord, '手撕鸡拼猪手饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 29 AS ord, '手撕鸡拼猪耳饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 30 AS ord, '手撕鸡拼猪舌饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 31 AS ord, '手撕鸡拼大肠饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 32 AS ord, '手撕鸡拼五花肉饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 33 AS ord, '手撕鸡拼牛腩饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 34 AS ord, '手撕鸡拼肉卷饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 35 AS ord, '手撕鸡拼叉烧饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 36 AS ord, '手撕鸡拼卤蛋饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 37 AS ord, '手撕鸡拼煎蛋饭' AS name, 370 AS price, '份' AS unit
  UNION ALL SELECT 38 AS ord, '烧鸭拼叉烧饭' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 39 AS ord, '烧鸭饭' AS name, 340 AS price, '份' AS unit
  UNION ALL SELECT 40 AS ord, '烧鸭拼隆江猪脚饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 41 AS ord, '烧鸭拼猪舌头饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 42 AS ord, '烧鸭拼猪大肠饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 43 AS ord, '烧鸭拼猪耳朵饭' AS name, 390 AS price, '份' AS unit
  UNION ALL SELECT 44 AS ord, '烧鸭拼卤鸡腿饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 45 AS ord, '烧鸭拼肉卷饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 46 AS ord, '烧鸭拼五花肉饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 47 AS ord, '烧鸭拼牛腩饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 48 AS ord, '烧鸭拼白切鸡饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 49 AS ord, '烧鸭拼大肠饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 50 AS ord, '烧鸭拼猪蹄饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 51 AS ord, '烧鸭拼手撕鸡饭' AS name, 460 AS price, '份' AS unit
  UNION ALL SELECT 52 AS ord, '叉烧拼肉卷饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 53 AS ord, '叉烧拼五花肉饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 54 AS ord, '叉烧拼牛腩饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 55 AS ord, '叉烧卤鸡腿饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 56 AS ord, '叉烧拼猪手饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 57 AS ord, '猪小肠粉肠拼猪脚饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 58 AS ord, '猪小肠粉肠拼猪蹄饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 59 AS ord, '猪小肠粉肠拼叉烧饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 60 AS ord, '猪小肠粉肠拼猪耳饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 61 AS ord, '猪小肠粉肠拼猪大肠饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 62 AS ord, '猪小肠粉肠拼猪舌饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 63 AS ord, '猪小肠粉肠拼肉卷饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 64 AS ord, '猪小肠粉肠拼五花肉饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 65 AS ord, '猪小肠粉肠拼白切鸡饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 66 AS ord, '猪小肠粉肠拼卤鸡腿饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 67 AS ord, '猪小肠粉肠拼手撕鸡饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 68 AS ord, '猪小肠粉肠拼牛腩饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 69 AS ord, '猪小肠粉肠拼烧鸭饭' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 70 AS ord, '猪小肠粉肠拼卤蛋饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 71 AS ord, '猪小肠粉肠拼煎蛋饭' AS name, 360 AS price, '份' AS unit
  UNION ALL SELECT 72 AS ord, '猪杂汤河粉' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 73 AS ord, '猪杂汤面' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 74 AS ord, '猪杂汤米粉' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 75 AS ord, '猪杂汤饭' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 76 AS ord, '海鲜汤河粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 77 AS ord, '海鲜汤面' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 78 AS ord, '海鲜汤米粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 79 AS ord, '海鲜汤饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 80 AS ord, '牛腩汤河粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 81 AS ord, '牛腩汤面' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 82 AS ord, '牛腩汤米粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 83 AS ord, '生腌花蟹' AS name, 980 AS price, '份' AS unit
  UNION ALL SELECT 84 AS ord, '生腌沙虾' AS name, 880 AS price, '份' AS unit
  UNION ALL SELECT 85 AS ord, '生腌皮皮虾' AS name, 580 AS price, '份' AS unit
  UNION ALL SELECT 86 AS ord, '纯猪杂汤' AS name, 300 AS price, '份' AS unit
  UNION ALL SELECT 87 AS ord, '海鲜青菜汤' AS name, 430 AS price, '份' AS unit
  UNION ALL SELECT 88 AS ord, '牛肉丸汤' AS name, 390 AS price, '份' AS unit
  UNION ALL SELECT 89 AS ord, '牛肉汤河粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 90 AS ord, '牛肉汤米粉' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 91 AS ord, '牛肉汤面' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 92 AS ord, '牛肉汤饭' AS name, 330 AS price, '份' AS unit
  UNION ALL SELECT 93 AS ord, '隆江猪脚' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 94 AS ord, '叉烧' AS name, 550 AS price, '份' AS unit
  UNION ALL SELECT 95 AS ord, '白切鸡(半只)' AS name, 650 AS price, '半只' AS unit
  UNION ALL SELECT 96 AS ord, '白切鸡(一只)' AS name, 1280 AS price, '一只' AS unit
  UNION ALL SELECT 97 AS ord, '猪大肠' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 98 AS ord, '广式牛腩' AS name, 550 AS price, '份' AS unit
  UNION ALL SELECT 99 AS ord, '卤猪舌' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 100 AS ord, '卤五花肉' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 101 AS ord, '凉拌猪耳' AS name, 400 AS price, '份' AS unit
  UNION ALL SELECT 102 AS ord, '凉拌猪舌头' AS name, 450 AS price, '份' AS unit
  UNION ALL SELECT 103 AS ord, '秘制猪蹄' AS name, 550 AS price, '份' AS unit
  UNION ALL SELECT 104 AS ord, '手撕鸡' AS name, 680 AS price, '份' AS unit
  UNION ALL SELECT 105 AS ord, '烧鸭(份)' AS name, 800 AS price, '份' AS unit
  UNION ALL SELECT 106 AS ord, '烧鸭(半只)' AS name, 1500 AS price, '半只' AS unit
  UNION ALL SELECT 107 AS ord, '烧鸭(一只)' AS name, 2600 AS price, '一只' AS unit
  UNION ALL SELECT 108 AS ord, '卤味拼盘(猪舌五花肉猪耳)' AS name, 980 AS price, '份' AS unit
  UNION ALL SELECT 109 AS ord, '单点肉卷' AS name, 500 AS price, '份' AS unit
  UNION ALL SELECT 110 AS ord, '卤鸡腿' AS name, 240 AS price, '份' AS unit
  UNION ALL SELECT 111 AS ord, '烧鸭腿' AS name, 350 AS price, '份' AS unit
  UNION ALL SELECT 112 AS ord, '整个猪脚' AS name, 3300 AS price, '个' AS unit
  UNION ALL SELECT 113 AS ord, '猪小肠粉' AS name, 500 AS price, '份' AS unit
  UNION ALL SELECT 114 AS ord, '花旗参炖乌鸡' AS name, 300 AS price, '份' AS unit
  UNION ALL SELECT 115 AS ord, '党参炖老鸭' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 116 AS ord, '龙骨炖五指毛桃' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 117 AS ord, '龙骨炖虫草花' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 118 AS ord, '龙骨炖马卡' AS name, 300 AS price, '份' AS unit
  UNION ALL SELECT 119 AS ord, '龙骨炖鸡骨草' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 120 AS ord, '龙骨炖当归' AS name, 300 AS price, '份' AS unit
  UNION ALL SELECT 121 AS ord, '大葱肉饺子' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 122 AS ord, '芹菜肉饺子' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 123 AS ord, '韭菜肉饺子' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 124 AS ord, '香菇肉饺子' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 125 AS ord, '苦瓜排骨汤' AS name, 120 AS price, '份' AS unit
  UNION ALL SELECT 126 AS ord, '白米饭' AS name, 50 AS price, '份' AS unit
  UNION ALL SELECT 127 AS ord, '凉拌黄瓜' AS name, 290 AS price, '份' AS unit
  UNION ALL SELECT 128 AS ord, '煎荷包蛋' AS name, 70 AS price, '个' AS unit
  UNION ALL SELECT 129 AS ord, '卤蛋' AS name, 50 AS price, '个' AS unit
  UNION ALL SELECT 130 AS ord, '凉拌皮蛋' AS name, 500 AS price, '份' AS unit
  UNION ALL SELECT 131 AS ord, '凉拌牛肉' AS name, 560 AS price, '份' AS unit
  UNION ALL SELECT 132 AS ord, '可乐' AS name, 50 AS price, '瓶' AS unit
  UNION ALL SELECT 133 AS ord, '加多宝' AS name, 80 AS price, '瓶' AS unit
  UNION ALL SELECT 134 AS ord, '雪碧' AS name, 60 AS price, '瓶' AS unit
  UNION ALL SELECT 135 AS ord, '红牛' AS name, 100 AS price, '瓶' AS unit
  UNION ALL SELECT 136 AS ord, '酸菜单点' AS name, 180 AS price, '份' AS unit
  UNION ALL SELECT 137 AS ord, '秘制辣椒酱单点' AS name, 200 AS price, '罐' AS unit
) t
WHERE NOT EXISTS (SELECT 1 FROM menu_items WHERE restaurant_id = @rid);

SELECT @rid AS restaurant_id, COUNT(*) AS total_items, MIN(seq) AS min_seq, MAX(seq) AS max_seq
FROM menu_items WHERE restaurant_id = @rid;
COMMIT;
