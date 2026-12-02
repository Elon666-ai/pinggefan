#!/bin/bash
# 导入菜单：先备份，再导入，最后校验
set -euo pipefail

source /opt/dishbot/.env 2>/dev/null
SQL=/tmp/menu_import.sql
BACKUP=/tmp/dishbot-backup-$(date +%Y%m%d%H%M%S).sql

M() { mysql -udishbot -p"$MYSQL_PASSWORD" -h127.0.0.1 dishbot "$@" 2>/dev/null; }

echo "=== 导入前状态 ==="
M -e "SELECT (SELECT COUNT(*) FROM restaurants) AS restaurants,
             (SELECT COUNT(*) FROM menu_items) AS menu_items;"

echo "=== 备份现有数据 ==="
mysqldump -udishbot -p"$MYSQL_PASSWORD" -h127.0.0.1 dishbot > "$BACKUP" 2>/dev/null
echo "已备份到 $BACKUP ($(du -h "$BACKUP" | cut -f1))"

echo "=== 执行导入 ==="
M < "$SQL"

echo "=== 导入后校验 ==="
M -e "SELECT r.id, r.name, r.status, COUNT(mi.id) AS items
      FROM restaurants r LEFT JOIN menu_items mi ON mi.restaurant_id = r.id
      GROUP BY r.id, r.name, r.status;"

echo "=== 重复菜名检查（应为空） ==="
M -e "SELECT restaurant_id, name, COUNT(*) c FROM menu_items
      GROUP BY restaurant_id, name HAVING c > 1;"

echo "=== seq 连续性 ==="
M -e "SELECT MIN(seq) min_seq, MAX(seq) max_seq, COUNT(*) cnt,
             COUNT(DISTINCT seq) distinct_seq FROM menu_items;"

echo "=== 抽样 ==="
M -e "SELECT seq, name, price, unit FROM menu_items ORDER BY seq LIMIT 5;"
M -e "SELECT seq, name, price, unit FROM menu_items ORDER BY seq DESC LIMIT 3;"
