package repo

import (
	"database/sql"
	"time"

	"orderDishBot/internal/model"
)

// GetChatByInviteCode resolves a group from its website invite code.
func (db *DB) GetChatByInviteCode(code string) (*model.Chat, error) {
	row := db.QueryRow(`SELECT `+chatCols+` FROM chats WHERE invite_code = ?`, code)
	return scanChat(row)
}

// CreatePlatformChat creates a group that exists purely on the platform, with
// no Telegram chat bound. TelegramChatID stays NULL.
//
// inviteCode must be NULL rather than "" when absent: chats.invite_code has a
// UNIQUE index, and MySQL treats repeated NULLs as distinct but repeated ""
// as a duplicate — storing "" would make the second platform group fail.
func (db *DB) CreatePlatformChat(title string, leaderUserID, createdBy int64, inviteCode string) (*model.Chat, error) {
	res, err := db.Exec(`INSERT INTO chats(telegram_chat_id, title, leader_user_id, leader_bound_at, invite_code, status, created_by)
		VALUES(NULL,?,?,NOW(),?,'active',?)`, title, leaderUserID, nullIfEmpty(inviteCode), createdBy)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return db.GetChatByID(id)
}

// ListTelegramChats returns every group the bot is bound to, for the "bind a
// Telegram group" picker when creating a round on the website.
func (db *DB) ListTelegramChats() ([]model.Chat, error) {
	rows, err := db.Query(`SELECT ` + chatCols + ` FROM chats
		WHERE telegram_chat_id IS NOT NULL AND status <> 'archived'
		ORDER BY title`)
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

// UpdateChatTitle renames a group. For 1:1 groups the table name follows via
// RenameTablesByChat.
func (db *DB) UpdateChatTitle(chatID int64, title string) error {
	_, err := db.Exec(`UPDATE chats SET title = ? WHERE id = ?`, title, chatID)
	return err
}

// CountTablesByChat counts a group's tables, used to enforce one table per
// group (团 = 桌).
func (db *DB) CountTablesByChat(chatID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM dining_tables WHERE chat_id = ? AND deleted_at IS NULL`, chatID).Scan(&n)
	return n, err
}

// CountActiveTablesByChat counts a group's live rounds (anything not finished:
// cancelled / settled / failed). Used to decide whether a new 团 may be created
// for the group — finished rounds are history and must not block reuse.
func (db *DB) CountActiveTablesByChat(chatID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM dining_tables
		WHERE chat_id = ? AND deleted_at IS NULL
		  AND status IN ('open','succeeded','order_sent','supplement','serving','organizer_paid')`,
		chatID).Scan(&n)
	return n, err
}

// SetChatStatus sets a group's status (active/archived). Archiving hides it
// from the user's group list after its cancelled round is deleted; creating a
// round in the same group revives it.
func (db *DB) SetChatStatus(chatID int64, status string) error {
	_, err := db.Exec(`UPDATE chats SET status = ? WHERE id = ?`, status, chatID)
	return err
}

// RenameTablesByChat renames every table of a group so 团名=桌名 stays in sync
// after a rename. Historical tables are renamed too, keeping the group's list
// consistent.
func (db *DB) RenameTablesByChat(chatID int64, name string) error {
	_, err := db.Exec(`UPDATE dining_tables SET name = ? WHERE chat_id = ?`, name, chatID)
	return err
}

// AddChatMember records membership, promoting an existing member to the given
// role when it changes (e.g. a member becoming leader).
func (db *DB) AddChatMember(chatID, userID int64, role string) error {
	_, err := db.Exec(`INSERT INTO chat_members(chat_id, user_id, role) VALUES(?,?,?)
		ON DUPLICATE KEY UPDATE role = VALUES(role)`, chatID, userID, role)
	return err
}

// RebindChatLeaderAndMember atomically hands a group to a new leader: updates
// chats.leader_user_id and records the new leader as a member. Used when a
// platform group is created via the website.
func (db *DB) RebindChatLeaderAndMember(chatID, leaderUserID int64) error {
	return db.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE chats SET leader_user_id = ?, leader_bound_at = NOW()
			WHERE id = ?`, leaderUserID, chatID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO chat_members(chat_id, user_id, role) VALUES(?,?, 'leader')
			ON DUPLICATE KEY UPDATE role = 'leader'`, chatID, leaderUserID)
		return err
	})
}

func (db *DB) IsChatMember(chatID, userID int64) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM chat_members WHERE chat_id = ? AND user_id = ?`,
		chatID, userID).Scan(&n)
	return n > 0, err
}

// IsMemberOfLeaderGroups reports whether userID is an explicit member of any
// group led by leaderUserID. Used to validate recipients of leader red packets.
func (db *DB) IsMemberOfLeaderGroups(leaderUserID, userID int64) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM chats c
		JOIN chat_members cm ON cm.chat_id = c.id
		WHERE c.leader_user_id = ? AND cm.user_id = ?`, leaderUserID, userID).Scan(&n)
	return n > 0, err
}

func (db *DB) ChatMemberRole(chatID, userID int64) (string, error) {
	var role sql.NullString
	err := db.QueryRow(`SELECT role FROM chat_members WHERE chat_id = ? AND user_id = ?`,
		chatID, userID).Scan(&role)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return role.String, err
}

// ListChatMembers returns a group's members with their display names.
func (db *DB) ListChatMembers(chatID int64) ([]ChatMemberDetail, error) {
	rows, err := db.Query(`SELECT cm.user_id, u.display_name, cm.role, cm.joined_at
		FROM chat_members cm JOIN users u ON u.id = cm.user_id
		WHERE cm.chat_id = ? ORDER BY cm.role DESC, cm.joined_at`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ChatMemberDetail
	for rows.Next() {
		var m ChatMemberDetail
		var name sql.NullString
		if err := rows.Scan(&m.UserID, &name, &m.Role, &m.JoinedAt); err != nil {
			return nil, err
		}
		m.DisplayName = name.String
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChatMemberDetail is a member row joined with the user's display name.
type ChatMemberDetail struct {
	UserID      int64
	DisplayName string
	Role        string
	JoinedAt    time.Time
}

// chatColsQualified is chatCols with the `c.` alias, for joins against other
// tables that also have id/created_at (the bare names would be ambiguous).
const chatColsQualified = `c.id, c.telegram_chat_id, c.title, c.leader_user_id, c.leader_bound_at,
	c.invite_code, c.status, c.created_by, c.created_at`

// ListChatsByUser returns every group the user belongs to.
func (db *DB) ListChatsByUser(userID int64) ([]model.Chat, error) {
	rows, err := db.Query(`SELECT `+chatColsQualified+` FROM chats c
		JOIN chat_members cm ON cm.chat_id = c.id
		WHERE cm.user_id = ? AND c.status <> 'archived'
		ORDER BY cm.joined_at DESC`, userID)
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
