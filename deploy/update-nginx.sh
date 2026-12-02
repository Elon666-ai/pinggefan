#!/bin/bash
# 更新 nginx 配置：不再写死后台路径，整站转发给应用
set -euo pipefail

CONF=/etc/nginx/conf.d/pinggefan.conf
sudo cp "$CONF" "${CONF}.bak-$(date +%Y%m%d%H%M%S)"
sudo install -m 0644 /tmp/dishbot-deploy/nginx-pinggefan.conf "$CONF"

echo "=== 校验配置 ==="
if ! sudo nginx -t; then
    echo "配置有误，回滚"
    sudo cp "$(ls -t ${CONF}.bak-* | head -1)" "$CONF"
    sudo nginx -t
    exit 1
fi

sudo systemctl reload nginx
echo "nginx 已更新"
