package repo

import (
	"database/sql"

	"orderDishBot/internal/model"
)

func (db *DB) GetOrCreateUser(telegramUserID int64, displayName string) (*model.User, error) {
	u, err := db.GetUserByTelegramID(telegramUserID)
	if err == sql.ErrNoRows {
		res, err := db.Exec(`INSERT INTO users(telegram_user_id, display_name) VALUES(?,?)`, telegramUserID, displayName)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		return db.GetUser(id)
	}
	if err != nil {
		return nil, err
	}
	if displayName != "" && u.DisplayName != displayName {
		if _, err := db.Exec(`UPDATE users SET display_name = ? WHERE id = ?`, displayName, u.ID); err != nil {
			return nil, err
		}
		u.DisplayName = displayName
	}
	return u, nil
}

func (db *DB) GetUser(id int64) (*model.User, error) {
	row := db.QueryRow(`SELECT id, telegram_user_id, telegram_chat_id, display_name, phone, created_at FROM users WHERE id = ?`, id)
	return scanUser(row)
}

func (db *DB) GetUserByTelegramID(telegramUserID int64) (*model.User, error) {
	row := db.QueryRow(`SELECT id, telegram_user_id, telegram_chat_id, display_name, phone, created_at FROM users WHERE telegram_user_id = ?`, telegramUserID)
	return scanUser(row)
}

// SetUserPrivateChat records the private chat id so the bot can push messages later.
func (db *DB) SetUserPrivateChat(userID, chatID int64) error {
	_, err := db.Exec(`UPDATE users SET telegram_chat_id = ? WHERE id = ?`, chatID, userID)
	return err
}

func (db *DB) SetUserPhone(userID int64, phone string) error {
	_, err := db.Exec(`UPDATE users SET phone = ? WHERE id = ?`, phone, userID)
	return err
}

func scanUser(row *sql.Row) (*model.User, error) {
	var u model.User
	var chatID sql.NullInt64
	var name, phone sql.NullString
	if err := row.Scan(&u.ID, &u.TelegramUserID, &chatID, &name, &phone, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.TelegramChatID = chatID.Int64
	u.DisplayName = name.String
	u.Phone = phone.String
	return &u, nil
}

// Roles

func (db *DB) GrantRole(userID int64, role model.Role) error {
	_, err := db.Exec(`INSERT INTO roles(user_id, role, status) VALUES(?,?,'active')
		ON DUPLICATE KEY UPDATE status = 'active'`, userID, string(role))
	return err
}

func (db *DB) HasRole(userID int64, role model.Role) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM roles WHERE user_id = ? AND role = ? AND status = 'active'`,
		userID, string(role)).Scan(&n)
	return n > 0, err
}

// Leader delivery template

func (db *DB) GetLeaderTemplate(leaderUserID int64) (*model.LeaderTemplate, error) {
	row := db.QueryRow(`SELECT leader_user_id, delivery_address, delivery_time, contact_name, contact_phone, contact_time, updated_at
		FROM leader_templates WHERE leader_user_id = ?`, leaderUserID)
	var t model.LeaderTemplate
	var addr, dtime, cname, cphone, ctime sql.NullString
	if err := row.Scan(&t.LeaderUserID, &addr, &dtime, &cname, &cphone, &ctime, &t.UpdatedAt); err != nil {
		return nil, err
	}
	t.DeliveryAddress = addr.String
	t.DeliveryTime = dtime.String
	t.ContactName = cname.String
	t.ContactPhone = cphone.String
	t.ContactTime = ctime.String
	return &t, nil
}

func (db *DB) SaveLeaderTemplate(t *model.LeaderTemplate) error {
	_, err := db.Exec(`INSERT INTO leader_templates(leader_user_id, delivery_address, delivery_time, contact_name, contact_phone, contact_time)
		VALUES(?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE delivery_address=VALUES(delivery_address), delivery_time=VALUES(delivery_time),
			contact_name=VALUES(contact_name), contact_phone=VALUES(contact_phone), contact_time=VALUES(contact_time)`,
		t.LeaderUserID, t.DeliveryAddress, t.DeliveryTime, t.ContactName, t.ContactPhone, t.ContactTime)
	return err
}

// Chats

const chatCols = `id, telegram_chat_id, title, leader_user_id, leader_bound_at, invite_code, status, created_by, created_at`

func (db *DB) GetChatByID(id int64) (*model.Chat, error) {
	row := db.QueryRow(`SELECT `+chatCols+` FROM chats WHERE id = ?`, id)
	return scanChat(row)
}

// GetChatByTelegramID looks up a chat without creating one. Returns
// sql.ErrNoRows if the group hasn't been recorded yet (e.g. nobody has
// opened a table or used a command that touches chats there) — such a group
// can't have a leader bound either, so callers that only care about an
// already-bound leader can treat "not found" the same as "no leader".
func (db *DB) GetChatByTelegramID(telegramChatID int64) (*model.Chat, error) {
	row := db.QueryRow(`SELECT `+chatCols+` FROM chats WHERE telegram_chat_id = ?`, telegramChatID)
	return scanChat(row)
}

func (db *DB) GetOrCreateChat(telegramChatID int64, title string) (*model.Chat, error) {
	row := db.QueryRow(`SELECT `+chatCols+` FROM chats WHERE telegram_chat_id = ?`, telegramChatID)
	c, err := scanChat(row)
	if err == sql.ErrNoRows {
		res, err := db.Exec(`INSERT INTO chats(telegram_chat_id, title) VALUES(?,?)`, telegramChatID, title)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		return &model.Chat{ID: id, TelegramChatID: telegramChatID, Title: title}, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

func scanChat(row *sql.Row) (*model.Chat, error) {
	var c model.Chat
	var tgID, leaderID, createdBy sql.NullInt64
	var title, invite, status sql.NullString
	var boundAt sql.NullTime
	if err := row.Scan(&c.ID, &tgID, &title, &leaderID, &boundAt, &invite, &status, &createdBy, &c.CreatedAt); err != nil {
		return nil, err
	}
	fillChatNullables(&c, tgID, title, leaderID, boundAt, invite, status, createdBy)
	return &c, nil
}

func scanChatRows(rows *sql.Rows) (*model.Chat, error) {
	var c model.Chat
	var tgID, leaderID, createdBy sql.NullInt64
	var title, invite, status sql.NullString
	var boundAt sql.NullTime
	if err := rows.Scan(&c.ID, &tgID, &title, &leaderID, &boundAt, &invite, &status, &createdBy, &c.CreatedAt); err != nil {
		return nil, err
	}
	fillChatNullables(&c, tgID, title, leaderID, boundAt, invite, status, createdBy)
	return &c, nil
}

func fillChatNullables(c *model.Chat, tgID sql.NullInt64, title sql.NullString, leaderID sql.NullInt64,
	boundAt sql.NullTime, invite, status sql.NullString, createdBy sql.NullInt64) {
	c.TelegramChatID = tgID.Int64
	c.Title = title.String
	c.LeaderUserID = leaderID.Int64
	c.LeaderBoundAt = nullTime(boundAt)
	c.InviteCode = invite.String
	c.Status = status.String
	c.CreatedBy = createdBy.Int64
}

// BindChatLeader claims a group for a leader. The WHERE clause makes this
// atomic: if two leaders race to open the first table, only one binding wins
// and the other sees rowsAffected == 0.
func (db *DB) BindChatLeader(chatID, leaderUserID int64) (bool, error) {
	res, err := db.Exec(`UPDATE chats SET leader_user_id = ?, leader_bound_at = NOW()
		WHERE id = ? AND leader_user_id IS NULL`, leaderUserID, chatID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UnbindChatLeader releases a group so another leader can take it over.
func (db *DB) UnbindChatLeader(chatID int64) error {
	_, err := db.Exec(`UPDATE chats SET leader_user_id = NULL, leader_bound_at = NULL
		WHERE id = ?`, chatID)
	return err
}

// TransferChatLeader hands a group to a different leader.
func (db *DB) TransferChatLeader(chatID, leaderUserID int64) error {
	_, err := db.Exec(`UPDATE chats SET leader_user_id = ?, leader_bound_at = NOW()
		WHERE id = ?`, leaderUserID, chatID)
	return err
}

// ListBoundChats returns every group that has a leader bound, across all
// leaders. Used to reconcile a member's wallet when they only ever
// contacted the bot in private: their group membership lives on Telegram's
// side, not ours, so the caller checks each candidate chat via the Bot API.
func (db *DB) ListBoundChats() ([]model.Chat, error) {
	rows, err := db.Query(`SELECT ` + chatCols + ` FROM chats WHERE leader_user_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Chat
	for rows.Next() {
		c, err := scanChatRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ListChatsByLeader powers the leader console's group list.
func (db *DB) ListChatsByLeader(leaderUserID int64) ([]model.Chat, error) {
	rows, err := db.Query(`SELECT `+chatCols+` FROM chats
		WHERE leader_user_id = ? ORDER BY leader_bound_at DESC`, leaderUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Chat
	for rows.Next() {
		c, err := scanChatRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}
