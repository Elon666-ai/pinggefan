# Pinggefan 团餐网

基于 Telegram 的团餐机器人 + 独立网站，用于公司/社群内部的团餐拼单、点餐、结算与充值管理。

[![Pinggefan 团餐网](pingefan.jpg)](https://pinggefan.yygame.biz)

线上站点：<https://pinggefan.yygame.biz>

## 项目简介

Pinggefan 把原本只能通过 Telegram 群完成的团餐流程，升级为一个独立的 Web 平台：

- Telegram 负责通知与快捷入口
- 网站负责团管理、点餐、钱包、结算和运营后台
- 同一套 Go 业务服务同时服务 Bot、网站和外部 API

项目采用单二进制部署，前端资源通过 `go:embed` 打包进服务端，不依赖 Node 构建链。

## 主要功能

### 团与餐桌

- 创建团、绑定 Telegram 群或使用纯网站团
- 团主开桌、设置门槛、截止时间、送餐信息
- 成团 / 流团判定、提前截单、重开、复制餐桌
- 已结算 / 已取消餐桌自动归入历史列表并可折叠

### 点餐

- 网站、Telegram 群、外部 API 多入口点餐
- 菜单查看、菜品搜索、份数调整
- 补餐（历史功能）、换菜、取消单菜
- 点餐成功自动加入该团，无需团主审批
- 欠费会员禁止参与新团餐

### 提前点餐

- 网站一次配置本周 / 下周工作日午餐
- 团主开桌时自动把当天计划写入餐桌
- 余额不足、菜品下架等失败原因可查看并重试

### 每日套餐

- 支持按“星期 + 午餐/晚餐 + 菜码 + 套餐规格”点餐
- 网站按钮选择套餐与荤素菜码
- Telegram 按钮向导点餐
- `/status` 显示每人套餐的具体菜码组成

### 钱包与充值

- 团主 / 成员钱包、余额、账单、流水
- Gcash / 现金充值
- 充值截图 OCR 识别金额和参考号，辅助团主人工确认
- 团主可手动给成员发红包，用于部分退款
- 结算自动扣款，支持欠费记录与后续充值恢复

### 外部 API

- 用户可生成 / 查看 / 更新 / 删除 API Token
- 通过 Token 查询开放餐桌、菜单、已有订单
- 外部系统点餐；重复点餐返回已有订单
- 派餐后不可取消或重新点餐

### 运营后台

- 平台管理员管理餐馆、菜单、下单联络人
- 团主后台管理成员、充值、账单、流水、收款方式
- 店家后台管理菜单、餐桌和餐馆信息
- 平台管理员可编辑任意餐馆菜单

## 技术栈

- Go 1.25
- MySQL 8
- Vue 3（无构建链，内嵌单文件 SPA）
- Telegram Bot API（telebot v3）
- Tesseract OCR（Gcash 充值截图识别）
- systemd + Nginx 部署

## 目录结构

```text
.
├── cmd/server/          # 单二进制入口：Bot + 网站 + 调度器
├── internal/
│   ├── admin/           # 平台 / 店主 / 团主运营后台
│   ├── bot/             # Telegram Bot 命令、按钮、会话
│   ├── config/          # 配置加载
│   ├── domain/          # 团餐、钱包、结算等业务逻辑
│   ├── model/           # 数据模型
│   ├── notify/          # 通知 outbox 与重试
│   ├── repo/            # MySQL 数据访问与迁移
│   └── tgauth/          # Telegram 登录校验
├── website/             # 网站 API + 内嵌前端
│   └── assets/          # Vue3 SPA、CSS、Service Worker
├── store/               # 餐馆菜单与导入数据
├── deploy/              # systemd / Nginx / 部署脚本
└── bin/                 # 本地运行配置与构建产物（不入库）
```

## 快速开始

### 1. 准备 MySQL

```sql
CREATE DATABASE dishbot DEFAULT CHARSET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'dishbot'@'localhost' IDENTIFIED BY 'your-password';
GRANT ALL PRIVILEGES ON dishbot.* TO 'dishbot'@'localhost';
FLUSH PRIVILEGES;
```

数据库表会在服务启动时自动迁移。

### 2. 配置

```bash
cd bin
cp .env.example .env
```

填写：

```ini
APP_ENV=local
TELEGRAM_BOT_TOKEN=your-bot-token
ADMIN_TELEGRAM_IDS=your-telegram-id
MYSQL_PASSWORD=your-password
```

并按需修改 `bin/conf/dishbot.local.yml`。

### 3. 构建运行

```bash
go build -o bin/dishbot ./cmd/server
cd bin
./dishbot
```

Windows：

```powershell
go build -o bin\dishbot.exe .\cmd\server
cd bin
.\dishbot.exe
```

默认访问：<http://127.0.0.1:8090>

## 部署

Linux 生产环境通常使用 systemd + Nginx：

```bash
go build -o bin/dishbot ./cmd/server
```

- systemd 示例：`deploy/dishbot.service`
- 生产配置：`deploy/dishbot.prod.yml`
- Nginx 示例：`deploy/nginx-pinggefan.conf`
- 一键部署脚本：`deploy/deploy.sh`（构建、上传、替换、重启、健康检查）

OCR 功能依赖：

```bash
sudo apt-get install -y tesseract-ocr tesseract-ocr-eng
```

未安装时充值与点餐仍可正常使用，只是不会生成 OCR 识别结果。

## Telegram Bot 常用命令

```text
/menu            查看菜单
/order           点餐（每日套餐餐馆会启动按钮向导）
/dailyset        每日套餐按钮点餐
/status          查看当前餐桌进度与个人明细
/mytable         查看我的点单
/cancel          取消我的某道菜
/mytemplate      设置默认送餐信息
/opentable       开桌
/closetable      提前截单
/paid            代付并结算
/topup           充值
/topups          团主查看待确认充值
/confirmtopup    确认充值
/rejecttopup     退回充值
```

管理员还可用 `/newrestaurant`、`/claimlink`、`/setcontact` 等命令管理餐馆。

## 通知与可靠性

所有对外通知统一写入 `notifications` 表，由后台 dispatcher 持久化重试：

- 进程重启后继续投递
- 指数退避，最长间隔 5 分钟
- 超过存活期仍未送达的记录标记为 `dead`
- 订单投递成功后通过幂等 hook 推进餐桌状态

## License

[MIT](LICENSE)
