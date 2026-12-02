package repo

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

const tableCols = `id, name, chat_id, leader_user_id, restaurant_id, min_quantity, deadline,
	delivery_address, delivery_time, contact_name, contact_phone, contact_time,
	status, total_quantity, opened_at, closed_at, order_sent_at, organizer_paid_at, settled_at, cancelled_at,
	supplement_deadline, supplement_cutoff_minutes, serve_date, meal_type`

// defaultSupplementCutoffMinutes mirrors domain.DefaultSupplementCutoffMinutes
// (09:00) without importing the domain package (which imports this one).
const defaultSupplementCutoffMinutes = 9 * 60

func (db *DB) CreateDiningTable(t *model.DiningTable) (int64, error) {
	cutoff := t.SupplementCutoffMinutes
	if cutoff <= 0 {
		cutoff = defaultSupplementCutoffMinutes
	}
	meal := t.MealType
	if meal == "" {
		meal = model.MealLunch
	}
	res, err := db.Exec(`INSERT INTO dining_tables
		(name, chat_id, leader_user_id, restaurant_id, min_quantity, deadline,
		 delivery_address, delivery_time, contact_name, contact_phone, contact_time,
		 supplement_cutoff_minutes, serve_date, meal_type)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.Name, t.ChatID, t.LeaderUserID, t.RestaurantID, t.MinQuantity, t.Deadline,
		t.DeliveryAddress, t.DeliveryTime, t.ContactName, t.ContactPhone, t.ContactTime,
		cutoff, timePtrValue(t.ServeDate), meal)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (db *DB) GetDiningTable(id int64) (*model.DiningTable, error) {
	row := db.QueryRow(`SELECT `+tableCols+` FROM dining_tables WHERE id = ?`, id)
	return scanTable(row)
}

// GetOpenTableByChat returns the single open table of a group, if any.
func (db *DB) GetOpenTableByChat(chatID int64) (*model.DiningTable, error) {
	row := db.QueryRow(`SELECT `+tableCols+` FROM dining_tables WHERE chat_id = ? AND status = 'open' ORDER BY id DESC LIMIT 1`, chatID)
	return scanTable(row)
}

// GetLatestTableByChat returns the most recent table of a group regardless of status.
func (db *DB) GetLatestTableByChat(chatID int64) (*model.DiningTable, error) {
	row := db.QueryRow(`SELECT `+tableCols+` FROM dining_tables WHERE chat_id = ? AND deleted_at IS NULL ORDER BY id DESC LIMIT 1`, chatID)
	return scanTable(row)
}

// GetPayableTableByChat returns the group's table awaiting organizer payment
// (serving, i.e. 出餐时间 — the supplement window has closed), if any. Unlike
// GetLatestTableByChat this cannot return an unrelated table just because it
// happens to be newer — /paid must act on the round that was actually sent to
// the restaurant, not whichever table was opened most recently in the same
// group.
func (db *DB) GetPayableTableByChat(chatID int64) (*model.DiningTable, error) {
	row := db.QueryRow(`SELECT `+tableCols+` FROM dining_tables WHERE chat_id = ? AND status = 'serving' ORDER BY id DESC LIMIT 1`, chatID)
	return scanTable(row)
}

// GetSupplementableTableByChat always reports "no supplement window": post-order
// supplement ordering is disabled product-wide, so members can only add dishes
// while a table is still open. Kept for the caller's flow (bot text handler).
func (db *DB) GetSupplementableTableByChat(chatID int64, now time.Time) (*model.DiningTable, error) {
	return nil, sql.ErrNoRows
}

// ListTablesByChat returns a group's tables, newest first. Used by the
// website to show a group's current and past rounds.
func (db *DB) ListTablesByChat(chatID int64, limit int) ([]model.DiningTable, error) {
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables
		WHERE chat_id = ? AND deleted_at IS NULL ORDER BY id DESC LIMIT ?`, chatID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListTablesByRestaurant returns a restaurant's tables, newest first, for the
// shop owner's console and the member-facing restaurant page.
func (db *DB) ListTablesByRestaurant(restaurantID int64, limit int) ([]model.DiningTable, error) {
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables
		WHERE restaurant_id = ? AND deleted_at IS NULL ORDER BY id DESC LIMIT ?`, restaurantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListAllTables powers the platform-wide admin view.
func (db *DB) ListAllTables(limit int) ([]model.DiningTable, error) {
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables
		WHERE deleted_at IS NULL ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (db *DB) ListTablesByLeader(leaderUserID int64, limit int) ([]model.DiningTable, error) {
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables
		WHERE leader_user_id = ? AND deleted_at IS NULL ORDER BY id DESC LIMIT ?`, leaderUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListTablesByStatus returns every table in any of the given statuses, newest
// first. Used by the 应收账单 backfill after an upgrade.
func (db *DB) ListTablesByStatus(statuses ...model.TableStatus) ([]model.DiningTable, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(statuses))
	args := make([]any, len(statuses))
	for i, s := range statuses {
		placeholders[i] = "?"
		args[i] = string(s)
	}
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables
		WHERE status IN (`+strings.Join(placeholders, ",")+`) ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// AdvanceSupplementStatuses moves post-order rounds straight to 出餐时间.
// Supplement ordering is disabled, so 已下单 (and any leftover 补餐时间 rows)
// have nothing to wait for — they become 出餐时间 on the next tick, where the
// round awaits settlement. Guarded by status, so re-running is safe.
func (db *DB) AdvanceSupplementStatuses(now time.Time) error {
	_, err := db.Exec(`UPDATE dining_tables SET status = 'serving'
		WHERE status IN ('order_sent', 'supplement')`)
	return err
}

// ListExpiredOpenTables finds open tables whose deadline has passed, for the scheduler.
// CountOpenTablesByRestaurant reports how many group buys are still collecting
// orders for a restaurant. Bills are computed from the live menu price, so an
// owner editing prices mid-round would change what members end up paying.
func (db *DB) CountOpenTablesByRestaurant(restaurantID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM dining_tables
		WHERE restaurant_id = ? AND status = 'open'`, restaurantID).Scan(&n)
	return n, err
}

// CountActiveTablesByRestaurant counts rounds that haven't finished settling,
// i.e. those whose owner would still expect notifications.
func (db *DB) CountActiveTablesByRestaurant(restaurantID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM dining_tables
		WHERE restaurant_id = ?
		  AND status IN ('open','succeeded','order_sent','supplement','serving','organizer_paid')`,
		restaurantID).Scan(&n)
	return n, err
}

func (db *DB) ListExpiredOpenTables(now time.Time) ([]model.DiningTable, error) {
	rows, err := db.Query(`SELECT `+tableCols+` FROM dining_tables WHERE status = 'open' AND deadline <= ?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DiningTable
	for rows.Next() {
		t, err := scanTableRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// MarkOrderSent transitions a table to order_sent and opens its supplement
// window through supplementDeadline, so members can keep placing supplemental
// orders (handled at the domain/bot layer) until then.
func (db *DB) MarkOrderSent(id int64, supplementDeadline time.Time) error {
	_, err := db.Exec(`UPDATE dining_tables
		SET status = 'order_sent', order_sent_at = ?, supplement_deadline = ?
		WHERE id = ?`, time.Now(), supplementDeadline, id)
	return err
}

// MarkOrderSentIfSucceeded transitions succeeded -> order_sent atomically.
// Used by the outbox delivery hook so an inline success and a lingering
// outbox row can't both open the supplement window.
func (db *DB) MarkOrderSentIfSucceeded(id int64, supplementDeadline time.Time) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables
		SET status = 'order_sent', order_sent_at = ?, supplement_deadline = ?
		WHERE id = ? AND status = 'succeeded'`, time.Now(), supplementDeadline, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UpdateTableDelivery rewrites a round's delivery/contact fields. Used to fix
// the order copy before it is sent to the shop (the bot's open-table wizard
// collects these, the website lets the leader edit them before closing).
func (db *DB) UpdateTableDelivery(id int64, addr, dtime, cname, cphone, ctime string) error {
	_, err := db.Exec(`UPDATE dining_tables
		SET delivery_address = ?, delivery_time = ?, contact_name = ?, contact_phone = ?, contact_time = ?
		WHERE id = ?`, addr, dtime, cname, cphone, ctime, id)
	return err
}

func (db *DB) SetTableStatus(id int64, status model.TableStatus, tsColumn string) error {
	if tsColumn == "" {
		_, err := db.Exec(`UPDATE dining_tables SET status = ? WHERE id = ?`, string(status), id)
		return err
	}
	// tsColumn is a fixed internal identifier, never user input.
	_, err := db.Exec(`UPDATE dining_tables SET status = ?, `+tsColumn+` = ? WHERE id = ?`, string(status), time.Now(), id)
	return err
}

// MarkOrganizerPaid transitions order_sent/serving -> organizer_paid. With the
// supplement window disabled, a round may be settled as soon as it is sent to
// the shop (出餐时间) — the status guard is what stops paying a round that was
// never sent, so the caller must not skip it by writing the status directly.
func (db *DB) MarkOrganizerPaid(id int64) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables SET status = 'organizer_paid', organizer_paid_at = ?
		WHERE id = ? AND status IN ('order_sent', 'serving')`, time.Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (db *DB) SetTableTotalQuantity(id int64, qty int64) error {
	_, err := db.Exec(`UPDATE dining_tables SET total_quantity = ? WHERE id = ?`, qty, id)
	return err
}

// ReopenTable puts a round back into collection with a new deadline. Order
// lines are left untouched, so everyone who already ordered stays in. The
// status guard restricts this to rounds that can still change (failed /
// succeeded / order_sent / supplement) — once 出餐时间 (serving) begins the shop
// is preparing the order, and organizer_paid/settled must go through a refund
// path instead. This WHERE clause is the only thing standing between "reopen"
// and silently resurrecting a paid table.
func (db *DB) ReopenTable(id int64, deadline time.Time, minQuantity int64) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables
		SET status = 'open', deadline = ?, min_quantity = ?,
		    closed_at = NULL, order_sent_at = NULL, pinned_message_id = NULL,
		    supplement_deadline = NULL
		WHERE id = ? AND status IN ('failed', 'succeeded', 'order_sent', 'supplement')`,
		deadline, minQuantity, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ExtendDeadline changes an open table's deadline without touching orders or
// status. The status guard prevents racing a concurrent settlement: if the
// scheduler closed the table between the caller's read and this write, the
// update simply affects no row.
func (db *DB) ExtendDeadline(id int64, deadline time.Time) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables SET deadline = ? WHERE id = ? AND status = 'open'`,
		deadline, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// MarkTableRefunded transitions settled -> cancelled, for a round whose
// charges are being reversed via /refund. The status guard means this can
// only fire once and only on a table that actually went through settlement —
// it must not silently touch a table that was never charged in the first
// place, since that would misrepresent what happened.
func (db *DB) MarkTableRefunded(id int64) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables SET status = 'cancelled', cancelled_at = ?
		WHERE id = ? AND status = 'settled'`, time.Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CancelUnpaidTable transitions open/succeeded/order_sent/supplement/serving ->
// cancelled. These states share one property: no money has moved yet. The
// post-order ones may carry unpaid 应收账单, but those are dropped by the caller
// (not refunded), so cancelling is still a plain status flip. Once a round
// reaches organizer_paid/settled, cancelling must go through a refund first —
// that path is RefundTable, not this one.
func (db *DB) CancelUnpaidTable(id int64) (bool, error) {
	res, err := db.Exec(`UPDATE dining_tables SET status = 'cancelled', cancelled_at = ?
		WHERE id = ? AND status IN ('open', 'succeeded', 'order_sent', 'supplement', 'serving')`, time.Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SoftDeleteCancelledTablesByChat hides a group's cancelled tables from every
// list and from the one-table-per-group count, while keeping their bills/items
// for the record. Only cancelled tables are touched, so an active round can
// never be removed by accident.
func (db *DB) SoftDeleteCancelledTablesByChat(chatID int64) (int, error) {
	res, err := db.Exec(`UPDATE dining_tables SET deleted_at = NOW()
		WHERE chat_id = ? AND status = 'cancelled' AND deleted_at IS NULL`, chatID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (db *DB) SetTablePinnedMessage(id int64, messageID int) error {
	_, err := db.Exec(`UPDATE dining_tables SET pinned_message_id = ? WHERE id = ?`, messageID, id)
	return err
}

func (db *DB) GetTablePinnedMessage(id int64) (int, error) {
	var mid sql.NullInt64
	err := db.QueryRow(`SELECT pinned_message_id FROM dining_tables WHERE id = ?`, id).Scan(&mid)
	return int(mid.Int64), err
}

func scanTable(row *sql.Row) (*model.DiningTable, error) {
	var t model.DiningTable
	var addr, dtime, cname, cphone, ctime, mealType sql.NullString
	var closedAt, sentAt, paidAt, settledAt, cancelledAt, supplementDeadline, serveDate sql.NullTime
	if err := row.Scan(&t.ID, &t.Name, &t.ChatID, &t.LeaderUserID, &t.RestaurantID, &t.MinQuantity, &t.Deadline,
		&addr, &dtime, &cname, &cphone, &ctime,
		&t.Status, &t.TotalQuantity, &t.OpenedAt, &closedAt, &sentAt, &paidAt, &settledAt, &cancelledAt,
		&supplementDeadline, &t.SupplementCutoffMinutes, &serveDate, &mealType); err != nil {
		return nil, err
	}
	fillTableNullables(&t, addr, dtime, cname, cphone, ctime, closedAt, sentAt, paidAt, settledAt, cancelledAt, supplementDeadline, serveDate)
	t.MealType = mealType.String
	if t.MealType == "" {
		t.MealType = model.MealLunch
	}
	return &t, nil
}

func scanTableRows(rows *sql.Rows) (*model.DiningTable, error) {
	var t model.DiningTable
	var addr, dtime, cname, cphone, ctime, mealType sql.NullString
	var closedAt, sentAt, paidAt, settledAt, cancelledAt, supplementDeadline, serveDate sql.NullTime
	if err := rows.Scan(&t.ID, &t.Name, &t.ChatID, &t.LeaderUserID, &t.RestaurantID, &t.MinQuantity, &t.Deadline,
		&addr, &dtime, &cname, &cphone, &ctime,
		&t.Status, &t.TotalQuantity, &t.OpenedAt, &closedAt, &sentAt, &paidAt, &settledAt, &cancelledAt,
		&supplementDeadline, &t.SupplementCutoffMinutes, &serveDate, &mealType); err != nil {
		return nil, err
	}
	fillTableNullables(&t, addr, dtime, cname, cphone, ctime, closedAt, sentAt, paidAt, settledAt, cancelledAt, supplementDeadline, serveDate)
	t.MealType = mealType.String
	if t.MealType == "" {
		t.MealType = model.MealLunch
	}
	return &t, nil
}

func fillTableNullables(t *model.DiningTable, addr, dtime, cname, cphone, ctime sql.NullString,
	closedAt, sentAt, paidAt, settledAt, cancelledAt, supplementDeadline, serveDate sql.NullTime) {
	t.DeliveryAddress = addr.String
	t.DeliveryTime = dtime.String
	t.ContactName = cname.String
	t.ContactPhone = cphone.String
	t.ContactTime = ctime.String
	t.ClosedAt = nullTime(closedAt)
	t.OrderSentAt = nullTime(sentAt)
	t.OrganizerPaidAt = nullTime(paidAt)
	t.SettledAt = nullTime(settledAt)
	t.CancelledAt = nullTime(cancelledAt)
	t.SupplementDeadline = nullTime(supplementDeadline)
	t.ServeDate = nullTime(serveDate)
}

func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func timePtrValue(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

// Table items

// UpsertTableItem adds delta to the member's quantity for a dish, flooring at 0.
func (db *DB) UpsertTableItem(tableID, userID, menuItemID, delta int64) (int64, error) {
	return db.UpsertTableItemWithNote(tableID, userID, menuItemID, delta, "")
}

// UpsertTableItemWithNote is UpsertTableItem plus an optional note (used for
// daily-menu dish codes). An empty note keeps the existing note unchanged.
func (db *DB) UpsertTableItemWithNote(tableID, userID, menuItemID, delta int64, note string) (int64, error) {
	var current sql.NullInt64
	err := db.QueryRow(`SELECT quantity FROM table_items WHERE table_id = ? AND user_id = ? AND menu_item_id = ?`,
		tableID, userID, menuItemID).Scan(&current)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	newQty := current.Int64 + delta
	if newQty < 0 {
		newQty = 0
	}
	_, err = db.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity, note) VALUES(?,?,?,?,?)
		ON DUPLICATE KEY UPDATE quantity = VALUES(quantity),
			note = COALESCE(NULLIF(VALUES(note), ''), note)`,
		tableID, userID, menuItemID, newQty, nullIfEmpty(strings.TrimSpace(note)))
	return newQty, err
}

func (db *DB) SetTableItem(tableID, userID, menuItemID, qty int64) error {
	if qty < 0 {
		qty = 0
	}
	_, err := db.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity) VALUES(?,?,?,?)
		ON DUPLICATE KEY UPDATE quantity = VALUES(quantity)`, tableID, userID, menuItemID, qty)
	return err
}

type TableItemDetail struct {
	UserID       int64
	DisplayName  string
	MenuItemID   int64
	MenuItemName string
	Price        decimal.Decimal
	Unit         string
	Quantity     int64
	Note         string
	CreatedAt    time.Time
}

func (db *DB) ListTableItems(tableID int64) ([]TableItemDetail, error) {
	return db.queryTableItems(`
		SELECT ti.user_id, u.display_name, ti.menu_item_id, mi.name, mi.price, mi.unit, ti.quantity, ti.note
		FROM table_items ti
		JOIN users u ON u.id = ti.user_id
		JOIN menu_items mi ON mi.id = ti.menu_item_id
		WHERE ti.table_id = ? AND ti.quantity > 0
		ORDER BY u.display_name, mi.seq`, tableID)
}

func (db *DB) ListUserTableItems(tableID, userID int64) ([]TableItemDetail, error) {
	return db.queryTableItems(`
		SELECT ti.user_id, u.display_name, ti.menu_item_id, mi.name, mi.price, mi.unit, ti.quantity, ti.note
		FROM table_items ti
		JOIN users u ON u.id = ti.user_id
		JOIN menu_items mi ON mi.id = ti.menu_item_id
		WHERE ti.table_id = ? AND ti.user_id = ? AND ti.quantity > 0
		ORDER BY mi.seq`, tableID, userID)
}

func (db *DB) queryTableItems(query string, args ...interface{}) ([]TableItemDetail, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TableItemDetail
	for rows.Next() {
		var d TableItemDetail
		var price string
		var note sql.NullString
		if err := rows.Scan(&d.UserID, &d.DisplayName, &d.MenuItemID, &d.MenuItemName,
			&price, &d.Unit, &d.Quantity, &note); err != nil {
			return nil, err
		}
		d.Note = note.String
		p, err := decimal.NewFromString(price)
		if err != nil {
			return nil, err
		}
		d.Price = p
		out = append(out, d)
	}
	return out, rows.Err()
}

// TableVersion is a cheap change token for a table's order lines (count +
// latest update time), used by the SSE stream to push only real changes.
func (db *DB) TableVersion(tableID int64) (string, error) {
	var cnt int64
	var latest sql.NullString
	err := db.QueryRow(`SELECT COUNT(*), CAST(COALESCE(MAX(updated_at), '') AS CHAR)
		FROM table_items WHERE table_id = ? AND quantity > 0`, tableID).Scan(&cnt, &latest)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%s", cnt, latest.String), nil
}

func (db *DB) SumTableQuantity(tableID int64) (int64, error) {
	var total sql.NullInt64
	err := db.QueryRow(`SELECT SUM(quantity) FROM table_items WHERE table_id = ?`, tableID).Scan(&total)
	return total.Int64, err
}

// ReplaceUserTableItems overwrites everything a member has ordered on a
// table with a single dish/quantity, used by /reorder: the member's entire
// order on this table becomes just this one line, regardless of what they
// had before. Runs in a transaction so a crash mid-way never leaves the
// member with both the old and new dish charged.
func (db *DB) ReplaceUserTableItems(tableID, userID, menuItemID, qty int64) error {
	if qty < 0 {
		qty = 0
	}
	return db.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE table_items SET quantity = 0
			WHERE table_id = ? AND user_id = ?`, tableID, userID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity) VALUES(?,?,?,?)
			ON DUPLICATE KEY UPDATE quantity = VALUES(quantity)`, tableID, userID, menuItemID, qty)
		return err
	})
}

// CopyTableItems duplicates every order line from one table onto another,
// used by /duplicate to carry a round's orders over to a freshly opened
// table without touching the source table's own history. Returns how many
// lines were copied.
func (db *DB) CopyTableItems(srcTableID, dstTableID int64) (int, error) {
	res, err := db.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity)
		SELECT ?, user_id, menu_item_id, quantity FROM table_items
		WHERE table_id = ? AND quantity > 0`, dstTableID, srcTableID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
