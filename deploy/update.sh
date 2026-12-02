#!/bin/bash
# 更新二进制、配置与 systemd unit，并重启服务
set -euo pipefail

SRC=/tmp/dishbot-deploy
LOGS=/opt/dishbot/logs

echo "=== 准备日志与上传目录 ==="
sudo mkdir -p "$LOGS" /opt/dishbot/uploads
sudo chown dishbot:dishbot "$LOGS" /opt/dishbot/uploads
sudo chmod 0750 "$LOGS" /opt/dishbot/uploads

echo "=== 更新文件 ==="
sudo systemctl stop dishbot

# 旧的按天命名（dishbot-YYYY-MM-DD.log）改为新的归档命名，
# 避免与新格式 dishbot-YYYYMMDD-HHMMSS.log 混淆
sudo find "$LOGS" -name 'dishbot-????-??-??.log' -print0 2>/dev/null |
while IFS= read -r -d '' f; do
    base=$(basename "$f" .log)          # dishbot-2026-08-28
    day=${base#dishbot-}                # 2026-08-28
    compact=${day//-/}                  # 20260828
    sudo mv "$f" "$LOGS/dishbot-${compact}-000000.log"
    echo "  归档重命名: $(basename "$f") -> dishbot-${compact}-000000.log"
done

sudo install -o dishbot -g dishbot -m 0755 "$SRC/dishbot" /opt/dishbot/dishbot
sudo install -o dishbot -g dishbot -m 0644 "$SRC/dishbot.prod.yml" /opt/dishbot/conf/dishbot.prod.yml
sudo install -m 0644 "$SRC/dishbot.service" /etc/systemd/system/dishbot.service
sudo systemctl daemon-reload
sudo systemctl start dishbot
sleep 4

echo "=== 服务状态 ==="
systemctl is-active dishbot

echo "=== 日志目录 ==="
sudo ls -la "$LOGS"

echo "=== 当前日志 ==="
sudo tail -6 "$LOGS/dishbot.log" 2>/dev/null
