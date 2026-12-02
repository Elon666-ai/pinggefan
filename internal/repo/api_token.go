package repo

import (
	"database/sql"
	"time"

	"orderDishBot/internal/model"
)

func (db *DB) GetUserAPIToken(userID int64) (*model.UserAPIToken, error) {
	row := db.QueryRow(`SELECT user_id, token, created_at, updated_at, last_used_at
		FROM user_api_tokens WHERE user_id = ?`, userID)
	var t model.UserAPIToken
	var lastUsed sql.NullTime
	if err := row.Scan(&t.UserID, &t.Token, &t.CreatedAt, &t.UpdatedAt, &lastUsed); err != nil {
		return nil, err
	}
	t.LastUsedAt = nullTime(lastUsed)
	return &t, nil
}

// UpsertUserAPIToken creates or rotates a user's token. Rotation stamps a new
// updated_at and clears the previous last-used time.
func (db *DB) UpsertUserAPIToken(userID int64, token string) (*model.UserAPIToken, error) {
	if _, err := db.Exec(`INSERT INTO user_api_tokens(user_id, token)
		VALUES(?,?)
		ON DUPLICATE KEY UPDATE token = VALUES(token), updated_at = NOW(), last_used_at = NULL`,
		userID, token); err != nil {
		return nil, err
	}
	return db.GetUserAPIToken(userID)
}

func (db *DB) DeleteUserAPIToken(userID int64) (bool, error) {
	res, err := db.Exec(`DELETE FROM user_api_tokens WHERE user_id = ?`, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetUserByAPIToken resolves an API token to its user.
func (db *DB) GetUserByAPIToken(token string) (*model.User, error) {
	row := db.QueryRow(`SELECT u.id, u.telegram_user_id, u.telegram_chat_id,
		u.display_name, u.phone, u.created_at
		FROM user_api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.token = ?`, token)
	return scanUser(row)
}

func (db *DB) TouchUserAPIToken(userID int64) error {
	_, err := db.Exec(`UPDATE user_api_tokens SET last_used_at = ?
		WHERE user_id = ?`, time.Now(), userID)
	return err
}
