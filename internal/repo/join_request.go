package repo

import (
	"database/sql"

	"orderDishBot/internal/model"
)

const joinRequestCols = `id, chat_id, user_id, message, status, created_at, decided_at, decided_by`

// UpsertJoinRequest creates or re-opens a pending join request. Re-applying
// after a rejection resets the row to pending.
func (db *DB) UpsertJoinRequest(chatID, userID int64, message string) error {
	_, err := db.Exec(`INSERT INTO join_requests(chat_id, user_id, message, status, created_at, decided_at, decided_by)
		VALUES(?,?,?,'pending',NOW(),NULL,NULL)
		ON DUPLICATE KEY UPDATE status='pending', message=VALUES(message),
			created_at=NOW(), decided_at=NULL, decided_by=NULL`,
		chatID, userID, nullIfEmpty(message))
	return err
}

// ApprovePendingJoinRequest clears a pending request once the user has already
// become a member by ordering, so the leader no longer sees a stale request.
func (db *DB) ApprovePendingJoinRequest(chatID, userID, decidedBy int64) error {
	_, err := db.Exec(`UPDATE join_requests
		SET status = 'approved', decided_at = NOW(), decided_by = ?
		WHERE chat_id = ? AND user_id = ? AND status = 'pending'`,
		decidedBy, chatID, userID)
	return err
}

func (db *DB) GetJoinRequest(chatID, userID int64) (*model.JoinRequest, error) {
	row := db.QueryRow(`SELECT `+joinRequestCols+` FROM join_requests WHERE chat_id = ? AND user_id = ?`,
		chatID, userID)
	return scanJoinRequest(row)
}

// PendingJoinCountByChat reports how many requests await the leader's decision,
// for the group list badge.
func (db *DB) PendingJoinCountByChat(chatID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM join_requests WHERE chat_id = ? AND status = 'pending'`, chatID).Scan(&n)
	return n, err
}

// JoinRequestDetail joins a request with the requester's name and group title.
type JoinRequestDetail struct {
	model.JoinRequest
	RequesterName string
	ChatTitle     string
}

// ListPendingJoinRequestsByLeader returns all pending requests across the
// leader's groups, newest first.
func (db *DB) ListPendingJoinRequestsByLeader(leaderUserID int64) ([]JoinRequestDetail, error) {
	rows, err := db.Query(`SELECT jr.id, jr.chat_id, jr.user_id, jr.message, jr.status,
		jr.created_at, jr.decided_at, jr.decided_by, u.display_name, c.title
		FROM join_requests jr
		JOIN chats c ON c.id = jr.chat_id
		JOIN users u ON u.id = jr.user_id
		WHERE c.leader_user_id = ? AND jr.status = 'pending'
		ORDER BY jr.created_at`, leaderUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []JoinRequestDetail
	for rows.Next() {
		var d JoinRequestDetail
		var msg sql.NullString
		var decidedAt sql.NullTime
		var decidedBy sql.NullInt64
		var name, title sql.NullString
		if err := rows.Scan(&d.ID, &d.ChatID, &d.UserID, &msg, &d.Status,
			&d.CreatedAt, &decidedAt, &decidedBy, &name, &title); err != nil {
			return nil, err
		}
		d.Message = msg.String
		d.DecidedAt = nullTime(decidedAt)
		d.DecidedBy = decidedBy.Int64
		d.RequesterName = name.String
		d.ChatTitle = title.String
		out = append(out, d)
	}
	return out, rows.Err()
}

// DecideJoinRequest marks a pending request approved/rejected. It only affects
// a still-pending row and reports whether it changed anything.
func (db *DB) DecideJoinRequest(id, decidedBy int64, approve bool) (bool, error) {
	status := "rejected"
	if approve {
		status = "approved"
	}
	res, err := db.Exec(`UPDATE join_requests SET status = ?, decided_at = NOW(), decided_by = ?
		WHERE id = ? AND status = 'pending'`, status, decidedBy, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (db *DB) GetJoinRequestByID(id int64) (*model.JoinRequest, error) {
	row := db.QueryRow(`SELECT `+joinRequestCols+` FROM join_requests WHERE id = ?`, id)
	return scanJoinRequest(row)
}

func scanJoinRequest(row *sql.Row) (*model.JoinRequest, error) {
	var j model.JoinRequest
	var msg sql.NullString
	var decidedAt sql.NullTime
	var decidedBy sql.NullInt64
	if err := row.Scan(&j.ID, &j.ChatID, &j.UserID, &msg, &j.Status, &j.CreatedAt, &decidedAt, &decidedBy); err != nil {
		return nil, err
	}
	j.Message = msg.String
	j.DecidedAt = nullTime(decidedAt)
	j.DecidedBy = decidedBy.Int64
	return &j, nil
}
