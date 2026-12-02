package repo

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// UpsertAdvanceAuthorization records or refreshes a member's consent for the
// leader to auto-place advance orders at one restaurant.
func (db *DB) UpsertAdvanceAuthorization(userID, chatID, leaderUserID, restaurantID int64) (*model.AdvanceAuthorization, error) {
	_, err := db.Exec(`INSERT INTO advance_authorizations
		(user_id, chat_id, leader_user_id, restaurant_id, status, authorized_at, revoked_at)
		VALUES(?,?,?,?,'active',NOW(),NULL)
		ON DUPLICATE KEY UPDATE leader_user_id = VALUES(leader_user_id),
			status = 'active', authorized_at = NOW(), revoked_at = NULL`,
		userID, chatID, leaderUserID, restaurantID)
	if err != nil {
		return nil, err
	}
	return db.GetAdvanceAuthorization(userID, chatID, restaurantID)
}

func (db *DB) GetAdvanceAuthorizationByID(id int64) (*model.AdvanceAuthorization, error) {
	row := db.QueryRow(`SELECT id, user_id, chat_id, leader_user_id, restaurant_id,
		status, authorized_at, revoked_at
		FROM advance_authorizations WHERE id = ?`, id)
	return scanAdvanceAuthorization(row)
}

func (db *DB) GetAdvanceAuthorization(userID, chatID, restaurantID int64) (*model.AdvanceAuthorization, error) {
	row := db.QueryRow(`SELECT id, user_id, chat_id, leader_user_id, restaurant_id,
		status, authorized_at, revoked_at
		FROM advance_authorizations
		WHERE user_id = ? AND chat_id = ? AND restaurant_id = ?`,
		userID, chatID, restaurantID)
	return scanAdvanceAuthorization(row)
}

func (db *DB) RevokeAdvanceAuthorization(id, userID int64) error {
	res, err := db.Exec(`UPDATE advance_authorizations
		SET status = 'revoked', revoked_at = NOW()
		WHERE id = ? AND user_id = ? AND status = 'active'`, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("授权不存在或已撤销")
	}
	return nil
}

// GetAdvancePlan returns one member's plan for a group + restaurant + week.
func (db *DB) GetAdvancePlan(userID, chatID, restaurantID int64, weekStart time.Time) (*model.AdvancePlan, error) {
	row := db.QueryRow(`SELECT id, user_id, chat_id, leader_user_id, restaurant_id,
		week_start, status, created_at, updated_at
		FROM advance_plans
		WHERE user_id = ? AND chat_id = ? AND restaurant_id = ? AND week_start = ?`,
		userID, chatID, restaurantID, weekStart.Format("2006-01-02"))
	p, err := scanAdvancePlan(row)
	if err != nil {
		return nil, err
	}
	if err := db.loadAdvanceDays(p); err != nil {
		return nil, err
	}
	return p, nil
}

func (db *DB) GetAdvancePlanByID(id int64) (*model.AdvancePlan, error) {
	row := db.QueryRow(`SELECT id, user_id, chat_id, leader_user_id, restaurant_id,
		week_start, status, created_at, updated_at
		FROM advance_plans WHERE id = ?`, id)
	p, err := scanAdvancePlan(row)
	if err != nil {
		return nil, err
	}
	if err := db.loadAdvanceDays(p); err != nil {
		return nil, err
	}
	return p, nil
}

// ListAdvancePlans returns all of a member's plans for one group and week,
// across every restaurant.
func (db *DB) ListAdvancePlans(userID, chatID int64, weekStart time.Time) ([]model.AdvancePlan, error) {
	rows, err := db.Query(`SELECT id, user_id, chat_id, leader_user_id, restaurant_id,
		week_start, status, created_at, updated_at
		FROM advance_plans
		WHERE user_id = ? AND chat_id = ? AND week_start = ?
		ORDER BY restaurant_id`, userID, chatID, weekStart.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AdvancePlan
	for rows.Next() {
		p, err := scanAdvancePlanRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := db.loadAdvanceDays(&out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (db *DB) loadAdvanceDays(p *model.AdvancePlan) error {
	rows, err := db.Query(`SELECT id, plan_id, serve_date, status,
		applied_table_id, applied_at, fail_reason
		FROM advance_days WHERE plan_id = ? ORDER BY serve_date`, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()

	var days []model.AdvanceDay
	for rows.Next() {
		var d model.AdvanceDay
		var appliedTable sql.NullInt64
		var appliedAt sql.NullTime
		var reason sql.NullString
		if err := rows.Scan(&d.ID, &d.PlanID, &d.ServeDate, &d.Status,
			&appliedTable, &appliedAt, &reason); err != nil {
			return err
		}
		d.AppliedTableID = nullInt64Ptr(appliedTable)
		d.AppliedAt = nullTime(appliedAt)
		d.FailReason = reason.String
		d.TotalAmount = decimal.Zero
		days = append(days, d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range days {
		items, amount, qty, err := db.listAdvanceItems(days[i].ID)
		if err != nil {
			return err
		}
		days[i].Items = items
		days[i].TotalAmount = amount
		days[i].TotalQty = qty
	}
	p.Days = days
	return nil
}

func (db *DB) listAdvanceItems(dayID int64) ([]model.AdvanceItem, decimal.Decimal, int64, error) {
	rows, err := db.Query(`SELECT ai.id, ai.day_id, ai.menu_item_id, mi.name, mi.unit,
		ai.quantity, ai.unit_price
		FROM advance_items ai
		JOIN menu_items mi ON mi.id = ai.menu_item_id
		WHERE ai.day_id = ? ORDER BY mi.seq`, dayID)
	if err != nil {
		return nil, decimal.Zero, 0, err
	}
	defer rows.Close()

	var out []model.AdvanceItem
	amount := decimal.Zero
	var qty int64
	for rows.Next() {
		var it model.AdvanceItem
		var price string
		if err := rows.Scan(&it.ID, &it.DayID, &it.MenuItemID, &it.MenuItemName,
			&it.Unit, &it.Quantity, &price); err != nil {
			return nil, decimal.Zero, 0, err
		}
		p, err := decimal.NewFromString(price)
		if err != nil {
			return nil, decimal.Zero, 0, err
		}
		it.UnitPrice = p
		amount = amount.Add(p.Mul(decimal.NewFromInt(it.Quantity)))
		qty += it.Quantity
		out = append(out, it)
	}
	return out, amount, qty, rows.Err()
}

// SaveAdvancePlan inserts or replaces a plan and its editable days in one
// transaction. Days already applied/expired/cancelled are preserved by the
// caller; this method only writes the days it is given.
func (db *DB) SaveAdvancePlan(p *model.AdvancePlan) (int64, error) {
	var planID int64
	err := db.WithTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO advance_plans
			(user_id, chat_id, leader_user_id, restaurant_id, week_start, status)
			VALUES(?,?,?,?,?,'active')
			ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id),
				leader_user_id = VALUES(leader_user_id), status = 'active'`,
			p.UserID, p.ChatID, p.LeaderUserID, p.RestaurantID, p.WeekStart.Format("2006-01-02"))
		if err != nil {
			return err
		}
		planID, err = res.LastInsertId()
		if err != nil {
			return err
		}

		for i := range p.Days {
			d := &p.Days[i]
			status := model.AdvanceDayPending
			if len(d.Items) == 0 {
				status = model.AdvanceDaySkipped
			}
			res, err := tx.Exec(`INSERT INTO advance_days(plan_id, serve_date, status)
				VALUES(?,?,?)
				ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id)`,
				planID, d.ServeDate.Format("2006-01-02"), status)
			if err != nil {
				return err
			}
			dayID, err := res.LastInsertId()
			if err != nil {
				return err
			}

			// A day that already reached the table is immutable; leave it alone.
			var current string
			if err := tx.QueryRow(`SELECT status FROM advance_days WHERE id = ?`, dayID).Scan(&current); err != nil {
				return err
			}
			switch model.AdvanceDayStatus(current) {
			case model.AdvanceDayApplied, model.AdvanceDayExpired:
				continue
			}

			if _, err := tx.Exec(`DELETE FROM advance_items WHERE day_id = ?`, dayID); err != nil {
				return err
			}
			for _, it := range d.Items {
				if _, err := tx.Exec(`INSERT INTO advance_items
					(day_id, menu_item_id, quantity, unit_price) VALUES(?,?,?,?)`,
					dayID, it.MenuItemID, it.Quantity, it.UnitPrice.StringFixed(2)); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`UPDATE advance_days
				SET status = ?, fail_reason = NULL, applied_table_id = NULL, applied_at = NULL
				WHERE id = ?`, status, dayID); err != nil {
				return err
			}
		}
		return nil
	})
	return planID, err
}

// CancelAdvancePlan cancels a member's own plan. Applied days are kept; only
// not-yet-placed days are cancelled.
func (db *DB) CancelAdvancePlan(planID, userID int64) (bool, error) {
	var ok bool
	err := db.WithTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE advance_plans SET status = 'cancelled'
			WHERE id = ? AND user_id = ? AND status = 'active'`, planID, userID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		ok = true
		_, err = tx.Exec(`UPDATE advance_days SET status = 'cancelled', fail_reason = '计划已取消'
			WHERE plan_id = ? AND status IN ('pending','skipped','failed')`, planID)
		return err
	})
	return ok, err
}

// CancelPendingAdvanceDaysForAuth stops every not-yet-placed day for one
// member/group/restaurant after the member revokes auto-order consent.
func (db *DB) CancelPendingAdvanceDaysForAuth(userID, chatID, restaurantID int64) (int64, error) {
	var cancelled int64
	err := db.WithTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE advance_days d
			JOIN advance_plans p ON p.id = d.plan_id
			SET d.status = 'cancelled', d.fail_reason = '授权已撤销'
			WHERE p.user_id = ? AND p.chat_id = ? AND p.restaurant_id = ?
				AND p.status = 'active' AND d.status IN ('pending','skipped','failed')`,
			userID, chatID, restaurantID)
		if err != nil {
			return err
		}
		if cancelled, err = res.RowsAffected(); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE advance_plans SET status = 'cancelled'
			WHERE user_id = ? AND chat_id = ? AND restaurant_id = ? AND status = 'active'`,
			userID, chatID, restaurantID)
		return err
	})
	return cancelled, err
}

// AdvanceDayMatch is one pending planned day together with its plan, ready to
// be placed on a table.
type AdvanceDayMatch struct {
	Plan model.AdvancePlan
	Day  model.AdvanceDay
}

// ListPendingAdvanceMatches finds every pending advance order that belongs on
// the given table: same group, restaurant and serve date, active plan, active
// authorization and matching leader.
func (db *DB) ListPendingAdvanceMatches(chatID, restaurantID int64, serveDate time.Time) ([]AdvanceDayMatch, error) {
	rows, err := db.Query(`SELECT p.id, p.user_id, p.chat_id, p.leader_user_id,
		p.restaurant_id, p.week_start, p.status, p.created_at, p.updated_at,
		d.id, d.serve_date, d.status, d.applied_table_id, d.applied_at, d.fail_reason
		FROM advance_days d
		JOIN advance_plans p ON p.id = d.plan_id
		JOIN advance_authorizations a
			ON a.user_id = p.user_id AND a.chat_id = p.chat_id
			AND a.restaurant_id = p.restaurant_id AND a.status = 'active'
			AND a.leader_user_id = p.leader_user_id
		WHERE p.chat_id = ? AND p.restaurant_id = ? AND d.serve_date = ?
			AND p.status = 'active' AND d.status = 'pending'
		ORDER BY p.id`,
		chatID, restaurantID, serveDate.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AdvanceDayMatch
	for rows.Next() {
		var m AdvanceDayMatch
		var appliedTable sql.NullInt64
		var appliedAt sql.NullTime
		var reason sql.NullString
		if err := rows.Scan(&m.Plan.ID, &m.Plan.UserID, &m.Plan.ChatID, &m.Plan.LeaderUserID,
			&m.Plan.RestaurantID, &m.Plan.WeekStart, &m.Plan.Status,
			&m.Plan.CreatedAt, &m.Plan.UpdatedAt,
			&m.Day.ID, &m.Day.ServeDate, &m.Day.Status,
			&appliedTable, &appliedAt, &reason); err != nil {
			return nil, err
		}
		m.Day.PlanID = m.Plan.ID
		m.Day.AppliedTableID = nullInt64Ptr(appliedTable)
		m.Day.AppliedAt = nullTime(appliedAt)
		m.Day.FailReason = reason.String
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		items, amount, qty, err := db.listAdvanceItems(out[i].Day.ID)
		if err != nil {
			return nil, err
		}
		out[i].Day.Items = items
		out[i].Day.TotalAmount = amount
		out[i].Day.TotalQty = qty
	}
	return out, nil
}

// GetAdvanceDayWithPlan loads one day and its plan, used by retry.
func (db *DB) GetAdvanceDayWithPlan(dayID int64) (*model.AdvancePlan, *model.AdvanceDay, error) {
	row := db.QueryRow(`SELECT p.id, p.user_id, p.chat_id, p.leader_user_id,
		p.restaurant_id, p.week_start, p.status, p.created_at, p.updated_at,
		d.id, d.serve_date, d.status, d.applied_table_id, d.applied_at, d.fail_reason
		FROM advance_days d JOIN advance_plans p ON p.id = d.plan_id
		WHERE d.id = ?`, dayID)
	var p model.AdvancePlan
	var d model.AdvanceDay
	var appliedTable sql.NullInt64
	var appliedAt sql.NullTime
	var reason sql.NullString
	if err := row.Scan(&p.ID, &p.UserID, &p.ChatID, &p.LeaderUserID,
		&p.RestaurantID, &p.WeekStart, &p.Status, &p.CreatedAt, &p.UpdatedAt,
		&d.ID, &d.ServeDate, &d.Status, &appliedTable, &appliedAt, &reason); err != nil {
		return nil, nil, err
	}
	d.PlanID = p.ID
	d.AppliedTableID = nullInt64Ptr(appliedTable)
	d.AppliedAt = nullTime(appliedAt)
	d.FailReason = reason.String
	items, amount, qty, err := db.listAdvanceItems(d.ID)
	if err != nil {
		return nil, nil, err
	}
	d.Items = items
	d.TotalAmount = amount
	d.TotalQty = qty
	return &p, &d, nil
}

// ApplyAdvanceDay atomically claims a pending day and writes its items onto a
// table. Returns false when another caller already applied/cancelled it.
func (db *DB) ApplyAdvanceDay(dayID, tableID, userID int64, items []model.AdvanceItem) (bool, error) {
	applied := false
	err := db.WithTx(func(tx *sql.Tx) error {
		var tableStatus string
		if err := tx.QueryRow(`SELECT status FROM dining_tables WHERE id = ? FOR UPDATE`, tableID).Scan(&tableStatus); err != nil {
			return err
		}
		if model.TableStatus(tableStatus) != model.TableOpen {
			return nil
		}
		res, err := tx.Exec(`UPDATE advance_days
			SET status = 'applied', applied_table_id = ?, applied_at = NOW(), fail_reason = NULL
			WHERE id = ? AND status = 'pending'`, tableID, dayID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		for _, it := range items {
			if _, err := tx.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity)
				VALUES(?,?,?,?)
				ON DUPLICATE KEY UPDATE quantity = quantity + VALUES(quantity)`,
				tableID, userID, it.MenuItemID, it.Quantity); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE dining_tables SET total_quantity =
			(SELECT COALESCE(SUM(quantity),0) FROM table_items WHERE table_id = ?)
			WHERE id = ?`, tableID, tableID); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}

// MarkAdvanceDayFailed records why a pending day could not be placed.
func (db *DB) MarkAdvanceDayFailed(dayID int64, reason string) error {
	_, err := db.Exec(`UPDATE advance_days SET status = 'failed', fail_reason = ?
		WHERE id = ? AND status = 'pending'`, reason, dayID)
	return err
}

// SumPendingAdvanceAmount returns the live-price total of all pending advance
// days for one member under one leader. excludePlanID skips a plan being saved.
func (db *DB) SumPendingAdvanceAmount(userID, leaderUserID, excludePlanID int64) (decimal.Decimal, error) {
	rows, err := db.Query(`SELECT COALESCE(SUM(ai.quantity * mi.price), 0)
		FROM advance_items ai
		JOIN advance_days d ON d.id = ai.day_id
		JOIN advance_plans p ON p.id = d.plan_id
		JOIN menu_items mi ON mi.id = ai.menu_item_id
		WHERE p.user_id = ? AND p.leader_user_id = ?
			AND p.status = 'active' AND d.status = 'pending' AND p.id <> ?`,
		userID, leaderUserID, excludePlanID)
	if err != nil {
		return decimal.Zero, err
	}
	defer rows.Close()
	var total string
	if rows.Next() {
		if err := rows.Scan(&total); err != nil {
			return decimal.Zero, err
		}
	}
	if err := rows.Err(); err != nil {
		return decimal.Zero, err
	}
	amount, err := decimal.NewFromString(total)
	if err != nil {
		return decimal.Zero, err
	}
	return amount, nil
}

// ExpireAdvanceDays marks pending days whose calendar day has already passed.
func (db *DB) ExpireAdvanceDays(now time.Time) (int64, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	res, err := db.Exec(`UPDATE advance_days SET status = 'expired', fail_reason = '用餐日期已过'
		WHERE status = 'pending' AND serve_date < ?`, today.Format("2006-01-02"))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, err
}

func scanAdvanceAuthorization(row *sql.Row) (*model.AdvanceAuthorization, error) {
	var a model.AdvanceAuthorization
	var revokedAt sql.NullTime
	if err := row.Scan(&a.ID, &a.UserID, &a.ChatID, &a.LeaderUserID,
		&a.RestaurantID, &a.Status, &a.AuthorizedAt, &revokedAt); err != nil {
		return nil, err
	}
	a.RevokedAt = nullTime(revokedAt)
	return &a, nil
}

func scanAdvancePlan(row *sql.Row) (*model.AdvancePlan, error) {
	var p model.AdvancePlan
	if err := row.Scan(&p.ID, &p.UserID, &p.ChatID, &p.LeaderUserID,
		&p.RestaurantID, &p.WeekStart, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}

func scanAdvancePlanRows(rows *sql.Rows) (*model.AdvancePlan, error) {
	var p model.AdvancePlan
	if err := rows.Scan(&p.ID, &p.UserID, &p.ChatID, &p.LeaderUserID,
		&p.RestaurantID, &p.WeekStart, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}

func nullInt64Ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}
