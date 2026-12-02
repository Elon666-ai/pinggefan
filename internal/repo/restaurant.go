package repo

import (
	"database/sql"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func (db *DB) CreateRestaurant(name string, createdBy int64) (int64, error) {
	res, err := db.Exec(`INSERT INTO restaurants(name, created_by) VALUES(?,?)`, name, createdBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const restaurantCols = `id, name, status, owner_user_id, claim_token, address, phone, order_contact, created_by, created_at`

func (db *DB) GetRestaurant(id int64) (*model.Restaurant, error) {
	row := db.QueryRow(`SELECT `+restaurantCols+` FROM restaurants WHERE id = ?`, id)
	return scanRestaurant(row)
}

func (db *DB) GetRestaurantByClaimToken(token string) (*model.Restaurant, error) {
	row := db.QueryRow(`SELECT `+restaurantCols+` FROM restaurants WHERE claim_token = ?`, token)
	return scanRestaurant(row)
}

func (db *DB) GetRestaurantByOwner(ownerUserID int64) (*model.Restaurant, error) {
	row := db.QueryRow(`SELECT `+restaurantCols+` FROM restaurants WHERE owner_user_id = ? AND status = 'claimed' LIMIT 1`, ownerUserID)
	return scanRestaurant(row)
}

// ListRestaurantsByOwner returns every claimed restaurant a user owns. A user
// may own more than one (the platform never enforced a single-shop limit).
func (db *DB) ListRestaurantsByOwner(ownerUserID int64) ([]model.Restaurant, error) {
	rows, err := db.Query(`SELECT `+restaurantCols+` FROM restaurants
		WHERE owner_user_id = ? AND status = 'claimed' ORDER BY id`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRestaurantRows(rows)
}

func (db *DB) ListRestaurants() ([]model.Restaurant, error) {
	rows, err := db.Query(`SELECT ` + restaurantCols + ` FROM restaurants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRestaurantRows(rows)
}

// ListClaimedRestaurants returns restaurants available for opening a table.
func (db *DB) ListClaimedRestaurants() ([]model.Restaurant, error) {
	rows, err := db.Query(`SELECT ` + restaurantCols + ` FROM restaurants WHERE status = 'claimed' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRestaurantRows(rows)
}

// SetRestaurantOrderContact sets the Telegram handle shown as the ordering
// contact after a successful group-buy.
func (db *DB) SetRestaurantOrderContact(id int64, contact string) error {
	_, err := db.Exec(`UPDATE restaurants SET order_contact = ? WHERE id = ?`,
		nullIfEmpty(contact), id)
	return err
}

func (db *DB) SetRestaurantClaimToken(id int64, token string) error {
	_, err := db.Exec(`UPDATE restaurants SET claim_token = ? WHERE id = ?`, token, id)
	return err
}

// ClaimRestaurant binds an owner and clears the one-time claim token.
func (db *DB) ClaimRestaurant(id, ownerUserID int64) error {
	_, err := db.Exec(`UPDATE restaurants SET owner_user_id = ?, status = 'claimed', claim_token = NULL WHERE id = ?`,
		ownerUserID, id)
	return err
}

func (db *DB) DisableRestaurant(id int64) error {
	_, err := db.Exec(`UPDATE restaurants SET status = 'disabled' WHERE id = ?`, id)
	return err
}

func (db *DB) EnableRestaurant(id int64) error {
	// 恢复为未认领；若原本有店主，由调用方决定是否一并解绑
	_, err := db.Exec(`UPDATE restaurants SET status = 'unclaimed' WHERE id = ? AND status = 'disabled'`, id)
	return err
}

// UnclaimRestaurant releases a restaurant back to unclaimed state. Menu items
// and historical orders are untouched — only the owner binding is cleared, so
// a new owner can claim it later.
func (db *DB) UnclaimRestaurant(id int64) error {
	_, err := db.Exec(`UPDATE restaurants
		SET owner_user_id = NULL, status = 'unclaimed', claim_token = NULL
		WHERE id = ?`, id)
	return err
}

// CountRestaurantsOwnedBy reports how many restaurants a user still owns, so
// the caller can decide whether to revoke their shop_owner role.
func (db *DB) CountRestaurantsOwnedBy(userID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM restaurants
		WHERE owner_user_id = ? AND status = 'claimed'`, userID).Scan(&n)
	return n, err
}

func (db *DB) RevokeRole(userID int64, role model.Role) error {
	_, err := db.Exec(`UPDATE roles SET status = 'revoked'
		WHERE user_id = ? AND role = ?`, userID, string(role))
	return err
}

func scanRestaurant(row *sql.Row) (*model.Restaurant, error) {
	var r model.Restaurant
	var owner sql.NullInt64
	var token, addr, phone, contact sql.NullString
	if err := row.Scan(&r.ID, &r.Name, &r.Status, &owner, &token, &addr, &phone,
		&contact, &r.CreatedBy, &r.CreatedAt); err != nil {
		return nil, err
	}
	r.OwnerUserID = owner.Int64
	r.ClaimToken = token.String
	r.Address = addr.String
	r.Phone = phone.String
	r.OrderContact = contact.String
	return &r, nil
}

func scanRestaurantRows(rows *sql.Rows) ([]model.Restaurant, error) {
	var out []model.Restaurant
	for rows.Next() {
		var r model.Restaurant
		var owner sql.NullInt64
		var token, addr, phone, contact sql.NullString
		if err := rows.Scan(&r.ID, &r.Name, &r.Status, &owner, &token, &addr, &phone,
			&contact, &r.CreatedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.OwnerUserID = owner.Int64
		r.ClaimToken = token.String
		r.Address = addr.String
		r.Phone = phone.String
		r.OrderContact = contact.String
		out = append(out, r)
	}
	return out, rows.Err()
}

// Menu items

// ShiftMenuSeqs makes room at the front of the menu by pushing every existing
// item's seq up by delta. Applied in descending order so the unique-ish
// numbering never collides mid-update.
func (db *DB) ShiftMenuSeqs(restaurantID int64, delta int64) error {
	_, err := db.Exec(`UPDATE menu_items SET seq = seq + ?
		WHERE restaurant_id = ? ORDER BY seq DESC`, delta, restaurantID)
	return err
}

// UpsertMenuItemAtSeq places a dish at an exact position, updating it if a
// dish with the same name already exists. Used for pinned entries such as the
// weekly boxed meals that must lead the menu.
func (db *DB) UpsertMenuItemAtSeq(restaurantID, seq int64, name string,
	price decimal.Decimal, unit string) (int64, error) {

	existing, err := db.FindMenuItemByExactName(restaurantID, name)
	if err == nil {
		_, err = db.Exec(`UPDATE menu_items SET seq = ?, price = ?, unit = ?, is_active = 1
			WHERE id = ?`, seq, price.StringFixed(2), unit, existing.ID)
		return existing.ID, err
	}
	res, err := db.Exec(`INSERT INTO menu_items(restaurant_id, seq, name, price, unit)
		VALUES(?,?,?,?,?)`, restaurantID, seq, name, price.StringFixed(2), unit)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FindMenuItemByExactName avoids the LIKE matching used for ordering, which
// would confuse "周二盒饭" with "周二盒饭(09-01)".
func (db *DB) FindMenuItemByExactName(restaurantID int64, name string) (*model.MenuItem, error) {
	row := db.QueryRow(`SELECT `+menuCols+` FROM menu_items
		WHERE restaurant_id = ? AND name = ? LIMIT 1`, restaurantID, name)
	return scanMenuItem(row)
}

func (db *DB) AddMenuItem(restaurantID int64, name string, price decimal.Decimal, unit string) (int64, error) {
	var maxSeq sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(seq) FROM menu_items WHERE restaurant_id = ?`, restaurantID).Scan(&maxSeq); err != nil {
		return 0, err
	}
	res, err := db.Exec(`INSERT INTO menu_items(restaurant_id, seq, name, price, unit) VALUES(?,?,?,?,?)`,
		restaurantID, maxSeq.Int64+1, name, price.String(), unit)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const menuCols = `id, restaurant_id, seq, name, price, unit, is_active, created_at`

func (db *DB) ListMenuItems(restaurantID int64) ([]model.MenuItem, error) {
	rows, err := db.Query(`SELECT `+menuCols+` FROM menu_items WHERE restaurant_id = ? AND is_active = 1 ORDER BY seq`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.MenuItem
	for rows.Next() {
		m, err := scanMenuItemRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (db *DB) GetMenuItem(id int64) (*model.MenuItem, error) {
	row := db.QueryRow(`SELECT `+menuCols+` FROM menu_items WHERE id = ?`, id)
	return scanMenuItem(row)
}

func (db *DB) GetMenuItemBySeq(restaurantID, seq int64) (*model.MenuItem, error) {
	row := db.QueryRow(`SELECT `+menuCols+` FROM menu_items WHERE restaurant_id = ? AND seq = ? AND is_active = 1`, restaurantID, seq)
	return scanMenuItem(row)
}

func (db *DB) FindMenuItemByName(restaurantID int64, name string) (*model.MenuItem, error) {
	row := db.QueryRow(`SELECT `+menuCols+` FROM menu_items WHERE restaurant_id = ? AND name LIKE ? AND is_active = 1 ORDER BY seq LIMIT 1`,
		restaurantID, "%"+name+"%")
	return scanMenuItem(row)
}

func (db *DB) DeactivateMenuItem(id int64) error {
	_, err := db.Exec(`UPDATE menu_items SET is_active = 0 WHERE id = ?`, id)
	return err
}

func (db *DB) ReactivateMenuItem(id int64) error {
	_, err := db.Exec(`UPDATE menu_items SET is_active = 1 WHERE id = ?`, id)
	return err
}

func (db *DB) UpdateMenuItemPrice(id int64, price decimal.Decimal) error {
	_, err := db.Exec(`UPDATE menu_items SET price = ? WHERE id = ?`, price.StringFixed(2), id)
	return err
}

func (db *DB) UpdateMenuItem(id int64, name string, price decimal.Decimal, unit string) error {
	_, err := db.Exec(`UPDATE menu_items SET name = ?, price = ?, unit = ? WHERE id = ?`,
		name, price.StringFixed(2), unit, id)
	return err
}

// ListInactiveMenuItems returns dishes the owner has taken off the menu, so
// they can be restored without re-typing.
func (db *DB) ListInactiveMenuItems(restaurantID int64) ([]model.MenuItem, error) {
	rows, err := db.Query(`SELECT `+menuCols+` FROM menu_items WHERE restaurant_id = ? AND is_active = 0 ORDER BY seq`, restaurantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.MenuItem
	for rows.Next() {
		m, err := scanMenuItemRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// GetMenuItemBySeqAny finds a dish by seq regardless of active state, so the
// owner can operate on a dish they just removed.
func (db *DB) GetMenuItemBySeqAny(restaurantID, seq int64) (*model.MenuItem, error) {
	row := db.QueryRow(`SELECT `+menuCols+` FROM menu_items WHERE restaurant_id = ? AND seq = ?`, restaurantID, seq)
	return scanMenuItem(row)
}

func scanMenuItem(row *sql.Row) (*model.MenuItem, error) {
	var m model.MenuItem
	var price string
	var active int
	if err := row.Scan(&m.ID, &m.RestaurantID, &m.Seq, &m.Name, &price, &m.Unit, &active, &m.CreatedAt); err != nil {
		return nil, err
	}
	p, err := decimal.NewFromString(price)
	if err != nil {
		return nil, err
	}
	m.Price = p
	m.IsActive = active == 1
	return &m, nil
}

func scanMenuItemRows(rows *sql.Rows) (*model.MenuItem, error) {
	var m model.MenuItem
	var price string
	var active int
	if err := rows.Scan(&m.ID, &m.RestaurantID, &m.Seq, &m.Name, &price, &m.Unit, &active, &m.CreatedAt); err != nil {
		return nil, err
	}
	p, err := decimal.NewFromString(price)
	if err != nil {
		return nil, err
	}
	m.Price = p
	m.IsActive = active == 1
	return &m, nil
}
