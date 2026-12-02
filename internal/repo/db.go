package repo

import (
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

//go:embed all:migrations
var migrationsFS embed.FS

type DB struct {
	*sql.DB
}

func Open(dsn string) (*DB, error) {
	sqlDB, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetConnMaxLifetime(time.Hour)

	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("ping mysql: %w", err)
	}

	db := &DB{sqlDB}
	if err := db.migrate(); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := db.dropLegacyColumns(); err != nil {
		return nil, fmt.Errorf("drop legacy columns: %w", err)
	}
	if err := db.addMissingColumns(); err != nil {
		return nil, fmt.Errorf("add columns: %w", err)
	}
	if err := db.backfillServeDates(); err != nil {
		return nil, fmt.Errorf("backfill serve_date: %w", err)
	}
	if err := db.relaxLegacyConstraints(); err != nil {
		return nil, fmt.Errorf("relax constraints: %w", err)
	}
	if err := db.relaxChatTelegramID(); err != nil {
		return nil, fmt.Errorf("relax chats.telegram_chat_id: %w", err)
	}
	if err := db.ensureIndexes(); err != nil {
		return nil, fmt.Errorf("ensure indexes: %w", err)
	}
	if err := db.cleanupEmptyInviteCodes(); err != nil {
		return nil, fmt.Errorf("clean invite_code: %w", err)
	}
	return db, nil
}

// cleanupEmptyInviteCodes collapses the legacy empty invite_code ("") left by
// early platform-group creation to NULL. chats.invite_code is UNIQUE and MySQL
// treats repeated NULLs as distinct, so this is what allows more than one
// platform group to exist.
func (db *DB) cleanupEmptyInviteCodes() error {
	_, err := db.Exec(`UPDATE chats SET invite_code = NULL WHERE invite_code = ''`)
	return err
}

// ensureIndexes adds secondary/unique indexes idempotently (MySQL lacks
// CREATE INDEX IF NOT EXISTS). table/index/ddl are compile-time constants.
func (db *DB) ensureIndexes() error {
	indexes := []struct{ table, index, ddl string }{
		{"chats", "uk_chats_invite",
			"ALTER TABLE chats ADD UNIQUE KEY uk_chats_invite (invite_code)"},
		// 提前点餐按「团 + 餐厅 + 用餐日 + 状态」找餐桌
		{"dining_tables", "idx_tables_serve",
			"ALTER TABLE dining_tables ADD KEY idx_tables_serve (chat_id, restaurant_id, serve_date, status)"},
	}
	for _, ix := range indexes {
		exists, err := db.indexExists(ix.table, ix.index)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := db.Exec(ix.ddl); err != nil {
			return fmt.Errorf("add index %s.%s: %w", ix.table, ix.index, err)
		}
	}
	return nil
}

func (db *DB) indexExists(table, index string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
		table, index).Scan(&n)
	return n > 0, err
}

// relaxLegacyConstraints loosens columns that were NOT NULL before a table
// took on a second role. Leader tokens carry no restaurant, so that column
// must become nullable.
func (db *DB) relaxLegacyConstraints() error {
	// 收款码方式下账号文字可留空
	if nullable, err := db.columnIsNullable("payment_accounts", "account"); err == nil && !nullable {
		if _, err := db.Exec(`ALTER TABLE payment_accounts MODIFY account VARCHAR(255) NULL`); err != nil {
			return fmt.Errorf("relax payment_accounts.account: %w", err)
		}
	}

	nullable, err := db.columnIsNullable("store_access_tokens", "restaurant_id")
	if err != nil {
		return err
	}
	if nullable {
		return nil
	}
	// 先解除外键，否则无法修改列定义
	name, err := db.foreignKeyName("store_access_tokens", "restaurant_id")
	if err != nil {
		return err
	}
	if name != "" {
		if _, err := db.Exec("ALTER TABLE store_access_tokens DROP FOREIGN KEY " + name); err != nil {
			return fmt.Errorf("drop fk %s: %w", name, err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE store_access_tokens MODIFY restaurant_id BIGINT NULL`); err != nil {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE store_access_tokens
		ADD CONSTRAINT fk_sat_restaurant FOREIGN KEY (restaurant_id) REFERENCES restaurants(id)`); err != nil {
		return err
	}
	return nil
}

// relaxChatTelegramID makes chats.telegram_chat_id nullable so a group exists
// purely on the platform, with no Telegram chat bound (see design §6.1).
func (db *DB) relaxChatTelegramID() error {
	nullable, err := db.columnIsNullable("chats", "telegram_chat_id")
	if err != nil {
		return err
	}
	if nullable {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE chats MODIFY telegram_chat_id BIGINT NULL`)
	return err
}

func (db *DB) columnIsNullable(table, column string) (bool, error) {
	var v string
	err := db.QueryRow(`SELECT is_nullable FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
		table, column).Scan(&v)
	if err == sql.ErrNoRows {
		return true, nil // 列不存在时无需处理
	}
	return v == "YES", err
}

func (db *DB) foreignKeyName(table, column string) (string, error) {
	var name sql.NullString
	err := db.QueryRow(`SELECT constraint_name FROM information_schema.key_column_usage
		WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?
		  AND referenced_table_name IS NOT NULL LIMIT 1`, table, column).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name.String, err
}

// addMissingColumns applies additive schema changes idempotently. MySQL lacks
// ADD COLUMN IF NOT EXISTS, and the migration runner splits on ";" so a stored
// procedure won't survive — hence the existence check lives here.
func (db *DB) addMissingColumns() error {
	additions := []struct{ table, column, definition string }{
		{"dining_tables", "pinned_message_id",
			"INT NULL COMMENT '开桌公告消息 id，用于结束时取消置顶'"},
		// 同一张 token 表同时服务店主与团主，用途决定进入哪个后台
		{"store_access_tokens", "scope",
			"VARCHAR(16) NOT NULL DEFAULT 'store' COMMENT 'store=店主菜单, leader=团主后台'"},
		{"store_access_tokens", "leader_user_id",
			"BIGINT NULL COMMENT 'scope=leader 时指向团主'"},
		// 一个群只归属一位团主，首次开桌时自动绑定
		{"chats", "leader_user_id",
			"BIGINT NULL COMMENT '本群的团主，只有该团主可开桌'"},
		{"chats", "leader_bound_at",
			"DATETIME NULL COMMENT '团主绑定时间'"},
		// Gcash 改为上传收款码图片，account 字段退为可选的账号文字说明
		{"payment_accounts", "qr_path",
			"VARCHAR(255) NULL COMMENT '收款码图片相对路径'"},
		// 已下单后，成员仍可在补餐窗口内加单（盒饭除外），到此时间为止
		{"dining_tables", "supplement_deadline",
			"DATETIME NULL COMMENT '补餐截止时间，发单时按本桌配置计算'"},
		// 本桌的补餐截止时刻（当日分钟数），开桌时可配，默认 540 = 09:00
		{"dining_tables", "supplement_cutoff_minutes",
			"INT NOT NULL DEFAULT 540 COMMENT '补餐截止时刻（当日分钟数），默认540=09:00'"},
		// 软删除：已取消的团桌被删除后置为当前时间，列表与 1:1 计数都不再包含
		{"dining_tables", "deleted_at",
			"DATETIME NULL COMMENT '软删除时间，已取消团桌删除后写入'"},
		// 区分首次下单与后续补餐追加的订单，避免店主把两者混为一单
		{"restaurant_orders", "is_supplement",
			"TINYINT(1) NOT NULL DEFAULT 0 COMMENT '1=补餐追加订单，0=首次成团订单'"},
		// 平台化：团独立存在，TG 群退化为可选绑定；邀请码用于网页入团
		{"chats", "invite_code",
			"VARCHAR(16) NULL COMMENT '入团邀请码，纯平台团靠它邀请成员'"},
		{"chats", "status",
			"VARCHAR(16) NOT NULL DEFAULT 'active' COMMENT 'active/archived'"},
		{"chats", "created_by",
			"BIGINT NULL COMMENT '创建者用户 id'"},
		// 网页充值上传的凭证图片（Telegram 走 photo_file_id），以及来源区分
		{"topup_requests", "proof_path",
			"VARCHAR(255) NULL COMMENT '网页上传的充值凭证图片'"},
		{"topup_requests", "source",
			"VARCHAR(16) NOT NULL DEFAULT 'telegram' COMMENT 'telegram/web'"},
		// 站内通知的已读时间（channel=inapp 时使用）
		{"notifications", "read_at",
			"DATETIME NULL COMMENT '站内通知已读时间'"},
		// 用餐日期：提前点餐按它匹配「这桌是哪天的午餐」
		{"dining_tables", "serve_date",
			"DATE NULL COMMENT '用餐日期，提前点餐按此匹配'"},
		// 餐别：午餐/晚餐，用于每日轮换菜单
		{"dining_tables", "meal_type",
			"VARCHAR(16) NOT NULL DEFAULT 'lunch' COMMENT 'lunch=午餐, dinner=晚餐'"},
		// 团餐成功后展示的下单联系人（Telegram 用户名）
		{"restaurants", "order_contact",
			"VARCHAR(64) NULL COMMENT '下单联络人 Telegram 用户名，如 @zjf688'"},
		// 充值凭证 OCR（仅辅助团主核对，不自动入账）
		{"topup_requests", "ocr_text",
			"TEXT NULL COMMENT '充值凭证 OCR 原文'"},
		{"topup_requests", "ocr_amount",
			"DECIMAL(10,2) NULL COMMENT 'OCR 识别出的转账金额'"},
		{"topup_requests", "ocr_reference",
			"VARCHAR(64) NULL COMMENT 'OCR 识别出的转账参考号'"},
		{"topup_requests", "ocr_at",
			"DATETIME NULL COMMENT 'OCR 识别时间'"},
	}
	for _, a := range additions {
		exists, err := db.columnExists(a.table, a.column)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		// table/column/definition are compile-time constants, never user input
		if _, err := db.Exec("ALTER TABLE " + a.table + " ADD COLUMN " + a.column + " " + a.definition); err != nil {
			return fmt.Errorf("add %s.%s: %w", a.table, a.column, err)
		}
	}
	return nil
}

// backfillServeDates fills the new dining_tables.serve_date for historical
// rows. The deadline date is the best available approximation: most rounds are
// opened the evening before for the next day's lunch and close that morning.
func (db *DB) backfillServeDates() error {
	_, err := db.Exec(`UPDATE dining_tables SET serve_date = DATE(deadline)
		WHERE serve_date IS NULL`)
	return err
}

// dropLegacyColumns removes columns kept by earlier schema versions. MySQL has
// no DROP COLUMN IF EXISTS, and the migration runner splits on ";" so a stored
// procedure won't survive — hence the existence check lives here.
func (db *DB) dropLegacyColumns() error {
	// 门店链接取消了密码验证，清理遗留列
	legacy := []struct{ table, column string }{
		{"store_access_tokens", "password_hash"},
		{"store_access_tokens", "failed_attempts"},
		{"store_access_tokens", "locked_until"},
	}
	for _, l := range legacy {
		exists, err := db.columnExists(l.table, l.column)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		// table/column are compile-time constants, never user input
		if _, err := db.Exec("ALTER TABLE " + l.table + " DROP COLUMN " + l.column); err != nil {
			return fmt.Errorf("drop %s.%s: %w", l.table, l.column, err)
		}
	}
	return nil
}

func (db *DB) columnExists(table, column string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
		table, column).Scan(&n)
	return n > 0, err
}

func (db *DB) migrate() error {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		content, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		// MySQL driver executes one statement per call by default.
		for _, stmt := range splitStatements(string(content)) {
			if _, err := db.Exec(stmt); err != nil {
				return fmt.Errorf("apply %s: %w", name, err)
			}
		}
	}
	return nil
}

// splitStatements splits a SQL file on semicolons at end of line, skipping
// comment-only and blank fragments.
func splitStatements(content string) []string {
	parts := strings.Split(content, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		// drop fragments that consist solely of comments
		hasSQL := false
		for _, line := range strings.Split(trimmed, "\n") {
			l := strings.TrimSpace(line)
			if l != "" && !strings.HasPrefix(l, "--") {
				hasSQL = true
				break
			}
		}
		if hasSQL {
			out = append(out, trimmed)
		}
	}
	return out
}

// WithTx runs fn inside a transaction, rolling back on error.
func (db *DB) WithTx(fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
