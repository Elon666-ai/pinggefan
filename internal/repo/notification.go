package repo

import (
	"database/sql"
	"time"

	"orderDishBot/internal/model"
)

const notificationCols = `id, channel, target_id, kind, ref_type, ref_id, payload,
	status, attempts, next_attempt_at, last_error, created_at, sent_at, read_at`

// Enqueue persists an outbox notification. A zero NextAttemptAt means "due
// now". Returns the new row id.
func (db *DB) Enqueue(n *model.Notification) (int64, error) {
	next := n.NextAttemptAt
	if next.IsZero() {
		next = time.Now()
	}
	channel := n.Channel
	if channel == "" {
		channel = model.NotifyTelegramUser
	}
	res, err := db.Exec(`INSERT INTO notifications
		(channel, target_id, kind, ref_type, ref_id, payload, status, attempts, next_attempt_at)
		VALUES(?,?,?,?,?,?,'pending',0,?)`,
		string(channel), n.TargetID, n.Kind, nullStr(n.RefType), nullID(n.RefID), n.Payload, next)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimDue returns up to limit pending notifications whose retry time has
// arrived, oldest first.
func (db *DB) ClaimDue(now time.Time, limit int) ([]model.Notification, error) {
	rows, err := db.Query(`SELECT `+notificationCols+` FROM notifications
		WHERE status = 'pending' AND next_attempt_at <= ?
		ORDER BY next_attempt_at, id LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// CountPending reports how many notifications are still waiting, for health
// checks and admin views.
func (db *DB) CountPendingNotifications() (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM notifications WHERE status = 'pending'`).Scan(&n)
	return n, err
}

// HasPendingNotification reports whether an undelivered notification of this
// kind already exists for the referenced entity — used to avoid enqueuing the
// same order to the shop twice (e.g. /closetable racing /resend).
func (db *DB) HasPendingNotification(kind, refType string, refID int64) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM notifications
		WHERE kind = ? AND ref_type = ? AND ref_id = ? AND status = 'pending'`,
		kind, refType, refID).Scan(&n)
	return n > 0, err
}

func (db *DB) MarkNotificationSent(id int64) error {
	_, err := db.Exec(`UPDATE notifications SET status = 'sent', sent_at = NOW(), last_error = NULL
		WHERE id = ?`, id)
	return err
}

// MarkNotificationRetry keeps a row pending with the given attempt count and
// next try time; lastErr is stored for diagnostics.
func (db *DB) MarkNotificationRetry(id int64, attempts int, nextAt time.Time, lastErr string) error {
	_, err := db.Exec(`UPDATE notifications
		SET attempts = ?, next_attempt_at = ?, last_error = ?
		WHERE id = ? AND status = 'pending'`, attempts, nextAt, truncateErr(lastErr), id)
	return err
}

func (db *DB) MarkNotificationDead(id int64, lastErr string) error {
	_, err := db.Exec(`UPDATE notifications SET status = 'dead', last_error = ?
		WHERE id = ?`, truncateErr(lastErr), id)
	return err
}

func scanNotification(rows *sql.Rows) (*model.Notification, error) {
	var n model.Notification
	var channel, status string
	var refType, lastErr sql.NullString
	var refID sql.NullInt64
	var sentAt, readAt sql.NullTime
	if err := rows.Scan(&n.ID, &channel, &n.TargetID, &n.Kind, &refType, &refID, &n.Payload,
		&status, &n.Attempts, &n.NextAttemptAt, &lastErr, &n.CreatedAt, &sentAt, &readAt); err != nil {
		return nil, err
	}
	n.Channel = model.NotificationChannel(channel)
	n.Status = model.NotificationStatus(status)
	n.RefType = refType.String
	n.RefID = refID.Int64
	n.LastError = lastErr.String
	n.SentAt = nullTime(sentAt)
	n.ReadAt = nullTime(readAt)
	return &n, nil
}

// EnqueueInApp inserts an in-app notification that is immediately "sent"
// (there is no transport); it waits only for the user to read it.
func (db *DB) EnqueueInApp(userID int64, kind, payload string, refType string, refID int64) (int64, error) {
	res, err := db.Exec(`INSERT INTO notifications
		(channel, target_id, kind, ref_type, ref_id, payload, status, attempts, next_attempt_at, sent_at)
		VALUES('inapp',?,?,?,?,?,'sent',0,NOW(),NOW())`,
		userID, kind, nullStr(refType), nullID(refID), payload)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListInAppNotifications returns a user's in-app notifications, newest first.
func (db *DB) ListInAppNotifications(userID int64, limit int) ([]model.Notification, error) {
	rows, err := db.Query(`SELECT `+notificationCols+` FROM notifications
		WHERE channel = 'inapp' AND target_id = ?
		ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

func (db *DB) CountUnreadInApp(userID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(1) FROM notifications
		WHERE channel = 'inapp' AND target_id = ? AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

func (db *DB) MarkInAppRead(userID, id int64) error {
	_, err := db.Exec(`UPDATE notifications SET read_at = NOW()
		WHERE id = ? AND channel = 'inapp' AND target_id = ? AND read_at IS NULL`, id, userID)
	return err
}

func (db *DB) MarkAllInAppRead(userID int64) error {
	_, err := db.Exec(`UPDATE notifications SET read_at = NOW()
		WHERE channel = 'inapp' AND target_id = ? AND read_at IS NULL`, userID)
	return err
}

func nullStr(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func nullID(id int64) interface{} {
	if id == 0 {
		return nil
	}
	return id
}

func truncateErr(s string) string {
	const max = 255
	if len(s) <= max {
		return s
	}
	return s[:max]
}
