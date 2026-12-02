#!/bin/bash
D=pinggefan.yygame.biz

echo "=== 1. HTTP 跳转 HTTPS ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code} 跳转:%{redirect_url}\n" "http://${D}/admin/login"

echo "=== 2. HTTPS 后台登录页 ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code} 大小:%{size_download}B 证书校验:%{ssl_verify_result}\n" \
  "https://${D}/admin/login"

echo "=== 3. 登录页内容检查 ==="
BODY=$(curl -sS -m 15 "https://${D}/admin/login")
echo "$BODY" | grep -q "telegram-widget.js" && echo "✓ 含 Telegram 登录组件" || echo "✗ 缺登录组件"
echo "$BODY" | grep -q "TG团餐网" && echo "✓ 站点标题正常" || echo "✗ 标题异常"
echo "$BODY" | grep -o 'data-telegram-login="[^"]*"' | head -1
echo "$BODY" | grep -o 'data-auth-url="[^"]*"' | head -1

echo "=== 4. 未登录访问后台首页应跳转 ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code} 跳转:%{redirect_url}\n" "https://${D}/admin/"

echo "=== 5. 裸 /admin 应 301 ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code} 跳转:%{redirect_url}\n" "https://${D}/admin"

echo "=== 6. 根路径应跳 /admin/ ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code} 跳转:%{redirect_url}\n" "https://${D}/"

echo "=== 7. 未定义路径应 404 ==="
curl -sS -m 15 -o /dev/null -w "状态:%{http_code}\n" "https://${D}/nonexistent"

echo "=== 8. 服务状态 ==="
systemctl is-active dishbot nginx mysql | tr '\n' ' '; echo
echo "开机自启: $(systemctl is-enabled dishbot)"

echo "=== 9. 端口仅监听本机 ==="
sudo ss -lntp | grep 18091

echo "=== 10. 证书有效期 ==="
echo | openssl s_client -connect ${D}:443 -servername ${D} 2>/dev/null | \
  openssl x509 -noout -subject -dates 2>/dev/null

echo "=== 11. 证书自动续期任务 ==="
systemctl list-timers 2>/dev/null | grep -i certbot || echo "(用 snap/cron 方式)"

echo "=== 12. 其他站点未受影响 ==="
for host in philhomex.com api.philhomex.com jenkins.tarsier007.com; do
  code=$(curl -sS -m 10 -o /dev/null -w "%{http_code}" -H "Host: ${host}" http://127.0.0.1/ 2>&1)
  echo "  ${host} -> ${code}"
done
