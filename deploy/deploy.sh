#!/usr/bin/env bash
#
# TG团餐网 一键部署（前后端一体）
#
# 后端与前端是同一个二进制：网站 SPA 通过 go:embed 打包在 cmd/server 里，
# 因此"部署前端"= 部署后端二进制，不需要单独上传静态文件。
#
# 用法（在 Git Bash / WSL / Linux 下执行）：
#   bash deploy/deploy.sh
#
# 可用环境变量覆盖默认值：
#   SSH_KEY      默认 /d/gitlab/ppcdn/deploy/ppcdn-prod.pem
#   SSH_TARGET   默认 ubuntu@54.169.66.180
#   REMOTE_DIR   默认 /opt/dishbot
#   SERVICE      默认 dishbot
#   SKIP_BUILD=1 跳过编译（仅在已手动构建时使用）
#
set -euo pipefail

SSH_KEY="${SSH_KEY:-/d/gitlab/ppcdn/deploy/ppcdn-prod.pem}"
SSH_TARGET="${SSH_TARGET:-ubuntu@54.169.66.180}"
REMOTE_DIR="${REMOTE_DIR:-/opt/dishbot}"
SERVICE="${SERVICE:-dishbot}"
PUBLIC_BASE="${PUBLIC_BASE:-https://pinggefan.yygame.biz}"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

OUT="bin/dishbot_linux"
REMOTE_TMP="/tmp/dishbot-deploy-new"

if [[ ! -f "$SSH_KEY" ]]; then
  echo "!! 找不到 SSH 私钥：$SSH_KEY" >&2
  echo "   可用 SSH_KEY=/path/to/key.pem bash deploy/deploy.sh 指定" >&2
  exit 1
fi

echo "==> [1/5] 构建 Linux amd64 二进制（前端资源随二进制打包）"
if [[ "${SKIP_BUILD:-0}" == "1" && -f "$OUT" ]]; then
  echo "    跳过构建（SKIP_BUILD=1）"
else
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$OUT" ./cmd/server
fi
LOCAL_SHA="$(sha256sum "$OUT" | awk '{print $1}')"
echo "    本地 sha256: $LOCAL_SHA"

echo "==> [2/5] 上传到 $SSH_TARGET"
scp -i "$SSH_KEY" "$OUT" "$SSH_TARGET:$REMOTE_TMP"

echo "==> [3/5] 校验上传完整性"
REMOTE_SHA="$(ssh -i "$SSH_KEY" "$SSH_TARGET" "sha256sum $REMOTE_TMP | cut -d' ' -f1")"
if [[ "$LOCAL_SHA" != "$REMOTE_SHA" ]]; then
  echo "!! 校验失败：本地 $LOCAL_SHA != 远端 $REMOTE_SHA" >&2
  exit 1
fi
echo "    远端 sha256 一致"

echo "==> [4/5] 部署（停止 → 备份 → 替换 → 启动）"
ssh -i "$SSH_KEY" "$SSH_TARGET" bash -s <<EOF
set -euo pipefail
NEW="$REMOTE_TMP"
sudo systemctl stop "$SERVICE"
sudo cp "$REMOTE_DIR/dishbot" "$REMOTE_DIR/dishbot.bak.\$(date +%Y%m%d%H%M%S)"
sudo install -o dishbot -g dishbot -m 0755 "\$NEW" "$REMOTE_DIR/dishbot"
sudo systemctl start "$SERVICE"
rm -f "\$NEW"
sleep 4
echo "    服务状态: \$(systemctl is-active "$SERVICE")"
sudo tail -6 "$REMOTE_DIR/logs/dishbot.log" || true
EOF

echo "==> [5/5] 对外验证"
if command -v curl >/dev/null 2>&1; then
  curl -fsS -o /dev/null -w "    $PUBLIC_BASE/            %{http_code}\n" "$PUBLIC_BASE/" || echo "    / 访问失败"
  curl -fsS -o /dev/null -w "    $PUBLIC_BASE/api/meta    %{http_code}\n" "$PUBLIC_BASE/api/meta" || echo "    /api/meta 访问失败"
else
  echo "    （未找到 curl，跳过）"
fi

echo "==> 完成。前端即 $PUBLIC_BASE（与后端同源，无需单独部署）"
