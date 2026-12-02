#!/bin/bash
# 步骤1：创建系统用户、目录，安装二进制与配置（尚不启动）
set -euo pipefail

echo "=== 创建 dishbot 系统用户 ==="
if id dishbot >/dev/null 2>&1; then
    echo "用户已存在，跳过"
else
    sudo useradd --system --home-dir /opt/dishbot --shell /usr/sbin/nologin dishbot
    echo "已创建"
fi

echo "=== 创建目录 ==="
sudo mkdir -p /opt/dishbot/conf
sudo chown -R dishbot:dishbot /opt/dishbot

echo "=== 安装二进制 ==="
sudo install -o dishbot -g dishbot -m 0755 /tmp/dishbot-deploy/dishbot /opt/dishbot/dishbot

echo "=== 安装配置 ==="
sudo install -o dishbot -g dishbot -m 0644 /tmp/dishbot-deploy/dishbot.prod.yml /opt/dishbot/conf/dishbot.prod.yml
# .env 含密钥，权限收紧到 0600
sudo install -o dishbot -g dishbot -m 0600 /tmp/dishbot-deploy/.env /opt/dishbot/.env

echo "=== 安装 systemd unit ==="
sudo install -m 0644 /tmp/dishbot-deploy/dishbot.service /etc/systemd/system/dishbot.service
sudo systemctl daemon-reload

echo "=== 结果 ==="
sudo ls -la /opt/dishbot/ /opt/dishbot/conf/
echo "完成（未启动，等待数据库凭据确认）"
