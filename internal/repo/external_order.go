package repo

import (
	"database/sql"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// OrderLineInput is one dish in an external API order.
type OrderLineInput struct {
	MenuItemID int64
	Quantity   int64
}

// UserTableOrder is one member's current order on a table, including the first
// time they ordered (used by the external API's duplicate response).
type UserTableOrder struct {
	Items       []TableItemDetail
	OrderedAt   time.Time
	TotalQty    int64
	TotalAmount decimal.Decimal
}

// ListOpenTableIDsForUser lists open tables in groups the user belongs to
// (leader or member), optionally narrowed to one group. Used by the external
// API so callers can discover the globally unique table_id.
func (db *DB) ListOpenTableIDsForUser(userID, chatID int64) ([]int64, error) {
	query := `SELECT t.id FROM dining_tables t
		JOIN chats c ON c.id = t.chat_id
		LEFT JOIN chat_members cm ON cm.chat_id = c.id AND cm.user_id = ?
		WHERE t.status = 'open' AND t.deleted_at IS NULL
			AND (c.leader_user_id = ? OR cm.user_id IS NOT NULL)`
	args := []any{userID, userID}
	if chatID != 0 {
		query += ` AND t.chat_id = ?`
		args = append(args, chatID)
	}
	query += ` ORDER BY t.id DESC LIMIT 100`

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// GetUserTableOrder loads one member's live order on a table.
func (db *DB) GetUserTableOrder(tableID, userID int64) (*UserTableOrder, error) {
	rows, err := db.Query(`SELECT ti.user_id, u.display_name, ti.menu_item_id, mi.name,
		mi.price, mi.unit, ti.quantity, ti.created_at
		FROM table_items ti
		JOIN users u ON u.id = ti.user_id
		JOIN menu_items mi ON mi.id = ti.menu_item_id
		WHERE ti.table_id = ? AND ti.user_id = ? AND ti.quantity > 0
		ORDER BY mi.seq`, tableID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &UserTableOrder{Items: []TableItemDetail{}, TotalAmount: decimal.Zero}
	for rows.Next() {
		var d TableItemDetail
		var price string
		if err := rows.Scan(&d.UserID, &d.DisplayName, &d.MenuItemID, &d.MenuItemName,
			&price, &d.Unit, &d.Quantity, &d.CreatedAt); err != nil {
			return nil, err
		}
		p, err := decimal.NewFromString(price)
		if err != nil {
			return nil, err
		}
		d.Price = p
		out.Items = append(out.Items, d)
		out.TotalQty += d.Quantity
		out.TotalAmount = out.TotalAmount.Add(p.Mul(decimal.NewFromInt(d.Quantity)))
		if out.OrderedAt.IsZero() || d.CreatedAt.Before(out.OrderedAt) {
			out.OrderedAt = d.CreatedAt
		}
	}
	return out, rows.Err()
}

// PlaceUserTableOrderOnce writes a member's order only if they have no live
// order on the table. The table row is locked first, so concurrent external
// calls for the same member are serialized and the second one observes the
// first order instead of adding duplicate dishes.
func (db *DB) PlaceUserTableOrderOnce(tableID, userID int64, lines []OrderLineInput) (bool, error) {
	placed := false
	err := db.WithTx(func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRow(`SELECT status FROM dining_tables WHERE id = ? FOR UPDATE`, tableID).Scan(&status); err != nil {
			return err
		}
		if model.TableStatus(status) != model.TableOpen {
			return nil
		}
		var existing int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM table_items
			WHERE table_id = ? AND user_id = ? AND quantity > 0`, tableID, userID).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}
		for _, line := range lines {
			if _, err := tx.Exec(`INSERT INTO table_items(table_id, user_id, menu_item_id, quantity)
				VALUES(?,?,?,?)
				ON DUPLICATE KEY UPDATE quantity = VALUES(quantity)`,
				tableID, userID, line.MenuItemID, line.Quantity); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE dining_tables SET total_quantity =
			(SELECT COALESCE(SUM(quantity),0) FROM table_items WHERE table_id = ?)
			WHERE id = ?`, tableID, tableID); err != nil {
			return err
		}
		placed = true
		return nil
	})
	return placed, err
}
