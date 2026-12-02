package repo

import (
	"database/sql"
	"time"

	"orderDishBot/internal/model"
)

const tokenCols = `id, scope, restaurant_id, leader_user_id, token, created_by,
	created_at, expires_at, revoked_at, last_used_at, use_count`

// CreateStoreAccessToken issues a shop-owner link for one restaurant.
func (db *DB) CreateStoreAccessToken(restaurantID int64, token string,
	createdBy int64, expiresAt time.Time) (int64, error) {
	res, err := db.Exec(`INSERT INTO store_access_tokens
		(scope, restaurant_id, token, created_by, expires_at)
		VALUES('store',?,?,?,?)`, restaurantID, token, createdBy, expiresAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateLeaderAccessToken issues a leader-console link.
func (db *DB) CreateLeaderAccessToken(leaderUserID int64, token string,
	createdBy int64, expiresAt time.Time) (int64, error) {
	res, err := db.Exec(`INSERT INTO store_access_tokens
		(scope, leader_user_id, token, created_by, expires_at)
		VALUES('leader',?,?,?,?)`, leaderUserID, token, createdBy, expiresAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// RevokeLeaderAccessTokens invalidates outstanding leader links, so issuing a
// new one retires the previous.
func (db *DB) RevokeLeaderAccessTokens(leaderUserID int64) error {
	_, err := db.Exec(`UPDATE store_access_tokens SET revoked_at = ?
		WHERE scope = 'leader' AND leader_user_id = ? AND revoked_at IS NULL`,
		time.Now(), leaderUserID)
	return err
}

func (db *DB) GetStoreAccessToken(token string) (*model.StoreAccessToken, error) {
	row := db.QueryRow(`SELECT `+tokenCols+` FROM store_access_tokens WHERE token = ?`, token)
	return scanAccessToken(row)
}

func (db *DB) GetStoreAccessTokenByID(id int64) (*model.StoreAccessToken, error) {
	row := db.QueryRow(`SELECT `+tokenCols+` FROM store_access_tokens WHERE id = ?`, id)
	return scanAccessToken(row)
}

// RevokeStoreAccessTokens invalidates every outstanding link for a restaurant,
// so issuing a new one implicitly retires the previous.
func (db *DB) RevokeStoreAccessTokens(restaurantID int64) error {
	_, err := db.Exec(`UPDATE store_access_tokens SET revoked_at = ?
		WHERE restaurant_id = ? AND revoked_at IS NULL`, time.Now(), restaurantID)
	return err
}

func (db *DB) MarkTokenUsed(id int64) error {
	_, err := db.Exec(`UPDATE store_access_tokens
		SET last_used_at = ?, use_count = use_count + 1
		WHERE id = ?`, time.Now(), id)
	return err
}

func scanAccessToken(row *sql.Row) (*model.StoreAccessToken, error) {
	var t model.StoreAccessToken
	var revoked, lastUsed sql.NullTime
	var restaurantID, leaderID sql.NullInt64
	if err := row.Scan(&t.ID, &t.Scope, &restaurantID, &leaderID, &t.Token, &t.CreatedBy,
		&t.CreatedAt, &t.ExpiresAt, &revoked, &lastUsed, &t.UseCount); err != nil {
		return nil, err
	}
	t.RestaurantID = restaurantID.Int64
	t.LeaderUserID = leaderID.Int64
	t.RevokedAt = nullTime(revoked)
	t.LastUsedAt = nullTime(lastUsed)
	return &t, nil
}

// Menu audit

func (db *DB) LogMenuChange(restaurantID int64, menuItemID *int64, action, detail, actor, ip string) error {
	_, err := db.Exec(`INSERT INTO menu_audit_logs
		(restaurant_id, menu_item_id, action, detail, actor, ip)
		VALUES(?,?,?,?,?,?)`, restaurantID, menuItemID, action, detail, actor, nullIfEmpty(ip))
	return err
}

func (db *DB) ListMenuAuditLogs(restaurantID int64, limit int) ([]model.MenuAuditLog, error) {
	rows, err := db.Query(`SELECT id, restaurant_id, menu_item_id, action, detail, actor, ip, created_at
		FROM menu_audit_logs WHERE restaurant_id = ? ORDER BY id DESC LIMIT ?`, restaurantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.MenuAuditLog
	for rows.Next() {
		var l model.MenuAuditLog
		var itemID sql.NullInt64
		var detail, ip sql.NullString
		if err := rows.Scan(&l.ID, &l.RestaurantID, &itemID, &l.Action, &detail,
			&l.Actor, &ip, &l.CreatedAt); err != nil {
			return nil, err
		}
		if itemID.Valid {
			l.MenuItemID = &itemID.Int64
		}
		l.Detail = detail.String
		l.IP = ip.String
		out = append(out, l)
	}
	return out, rows.Err()
}
