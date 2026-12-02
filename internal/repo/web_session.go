package repo

import (
	"database/sql"
	"time"

	"orderDishBot/internal/model"
)

const webSessionCols = `id, user_id, token_hash, active_chat_id, expires_at, last_seen_at, ip, user_agent, created_at`

func (db *DB) CreateWebSession(userID int64, tokenHash string, ttl time.Duration, ip, ua string) (*model.WebSession, error) {
	expires := time.Now().Add(ttl)
	res, err := db.Exec(`INSERT INTO web_sessions(user_id, token_hash, expires_at, last_seen_at, ip, user_agent)
		VALUES(?,?,?,NOW(),?,?)`, userID, tokenHash, expires, ip, ua)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return db.GetWebSessionByID(id)
}

func (db *DB) GetWebSessionByID(id int64) (*model.WebSession, error) {
	row := db.QueryRow(`SELECT `+webSessionCols+` FROM web_sessions WHERE id = ?`, id)
	return scanWebSession(row)
}

func (db *DB) GetWebSessionByTokenHash(hash string) (*model.WebSession, error) {
	row := db.QueryRow(`SELECT `+webSessionCols+` FROM web_sessions WHERE token_hash = ?`, hash)
	return scanWebSession(row)
}

func (db *DB) TouchWebSession(id int64) error {
	_, err := db.Exec(`UPDATE web_sessions SET last_seen_at = NOW() WHERE id = ?`, id)
	return err
}

func (db *DB) SetWebSessionActiveChat(id, chatID int64) error {
	_, err := db.Exec(`UPDATE web_sessions SET active_chat_id = ? WHERE id = ?`, nullID(chatID), id)
	return err
}

func (db *DB) DeleteWebSession(id int64) error {
	_, err := db.Exec(`DELETE FROM web_sessions WHERE id = ?`, id)
	return err
}

// DeleteExpiredWebSessions prunes sessions past their expiry; called
// periodically so the table doesn't grow without bound.
func (db *DB) DeleteExpiredWebSessions(now time.Time) (int64, error) {
	res, err := db.Exec(`DELETE FROM web_sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func scanWebSession(row *sql.Row) (*model.WebSession, error) {
	var s model.WebSession
	var activeChat sql.NullInt64
	var ip, ua sql.NullString
	if err := row.Scan(&s.ID, &s.UserID, &s.TokenHash, &activeChat, &s.ExpiresAt, &s.LastSeenAt,
		&ip, &ua, &s.CreatedAt); err != nil {
		return nil, err
	}
	s.ActiveChatID = activeChat.Int64
	s.IP = ip.String
	s.UserAgent = ua.String
	return &s, nil
}
