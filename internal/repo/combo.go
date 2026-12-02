package repo

import (
	"database/sql"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

const comboCols = `id, restaurant_id, name, week_start, price, unit, note, is_active, created_at, updated_at`

// UpsertComboMenu creates or replaces the weekly combo for a restaurant week.
// Re-importing the same week updates it rather than duplicating.
func (db *DB) UpsertComboMenu(m *model.ComboMenu) (int64, error) {
	_, err := db.Exec(`INSERT INTO combo_menus
		(restaurant_id, name, week_start, price, unit, note)
		VALUES(?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE
			name = VALUES(name), price = VALUES(price),
			unit = VALUES(unit), note = VALUES(note), is_active = 1`,
		m.RestaurantID, m.Name, m.WeekStart.Format("2006-01-02"),
		m.Price.StringFixed(2), m.Unit, nullIfEmpty(m.Note))
	if err != nil {
		return 0, err
	}
	existing, err := db.GetComboMenuByWeek(m.RestaurantID, m.WeekStart)
	if err != nil {
		return 0, err
	}
	return existing.ID, nil
}

// ReplaceComboDays swaps in a fresh set of daily combinations.
func (db *DB) ReplaceComboDays(comboID int64, days []model.ComboDay) error {
	return db.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM combo_days WHERE combo_menu_id = ?`, comboID); err != nil {
			return err
		}
		for _, d := range days {
			if _, err := tx.Exec(`INSERT INTO combo_days
				(combo_menu_id, weekday, serve_date, dishes) VALUES(?,?,?,?)`,
				comboID, d.Weekday, d.ServeDate.Format("2006-01-02"), d.Dishes); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) GetComboMenu(id int64) (*model.ComboMenu, error) {
	row := db.QueryRow(`SELECT `+comboCols+` FROM combo_menus WHERE id = ?`, id)
	m, err := scanComboMenu(row)
	if err != nil {
		return nil, err
	}
	m.Days, err = db.ListComboDays(m.ID)
	return m, err
}

func (db *DB) GetComboMenuByWeek(restaurantID int64, weekStart time.Time) (*model.ComboMenu, error) {
	row := db.QueryRow(`SELECT `+comboCols+` FROM combo_menus
		WHERE restaurant_id = ? AND week_start = ?`,
		restaurantID, weekStart.Format("2006-01-02"))
	return scanComboMenu(row)
}

// GetActiveComboForDate finds the combo covering a given serve date, which is
// how ordering resolves "today's boxed meal".
func (db *DB) GetActiveComboForDate(restaurantID int64, date time.Time) (*model.ComboMenu, *model.ComboDay, error) {
	d := date.Format("2006-01-02")
	row := db.QueryRow(`SELECT cm.`+`id, cm.restaurant_id, cm.name, cm.week_start, cm.price,
		cm.unit, cm.note, cm.is_active, cm.created_at, cm.updated_at
		FROM combo_menus cm
		JOIN combo_days cd ON cd.combo_menu_id = cm.id
		WHERE cm.restaurant_id = ? AND cd.serve_date = ?
		  AND cm.is_active = 1 AND cd.is_active = 1
		LIMIT 1`, restaurantID, d)
	m, err := scanComboMenu(row)
	if err != nil {
		return nil, nil, err
	}
	dayRow := db.QueryRow(`SELECT id, combo_menu_id, weekday, serve_date, dishes, is_active, created_at
		FROM combo_days WHERE combo_menu_id = ? AND serve_date = ?`, m.ID, d)
	day, err := scanComboDay(dayRow)
	if err != nil {
		return nil, nil, err
	}
	return m, day, nil
}

func (db *DB) ListComboMenus(restaurantID int64, limit int) ([]model.ComboMenu, error) {
	rows, err := db.Query(`SELECT `+comboCols+` FROM combo_menus
		WHERE restaurant_id = ? ORDER BY week_start DESC LIMIT ?`, restaurantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.ComboMenu
	for rows.Next() {
		m, err := scanComboMenuRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Days, err = db.ListComboDays(out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (db *DB) ListComboDays(comboID int64) ([]model.ComboDay, error) {
	rows, err := db.Query(`SELECT id, combo_menu_id, weekday, serve_date, dishes, is_active, created_at
		FROM combo_days WHERE combo_menu_id = ? ORDER BY weekday`, comboID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.ComboDay
	for rows.Next() {
		var d model.ComboDay
		var active int
		if err := rows.Scan(&d.ID, &d.ComboMenuID, &d.Weekday, &d.ServeDate,
			&d.Dishes, &active, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.IsActive = active == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

func (db *DB) SetComboMenuActive(id int64, active bool) error {
	v := 0
	if active {
		v = 1
	}
	_, err := db.Exec(`UPDATE combo_menus SET is_active = ? WHERE id = ?`, v, id)
	return err
}

func (db *DB) UpdateComboPrice(id int64, price decimal.Decimal) error {
	_, err := db.Exec(`UPDATE combo_menus SET price = ? WHERE id = ?`, price.StringFixed(2), id)
	return err
}

func scanComboMenu(row *sql.Row) (*model.ComboMenu, error) {
	var m model.ComboMenu
	var price string
	var note sql.NullString
	var active int
	if err := row.Scan(&m.ID, &m.RestaurantID, &m.Name, &m.WeekStart, &price,
		&m.Unit, &note, &active, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	p, err := decimal.NewFromString(price)
	if err != nil {
		return nil, err
	}
	m.Price = p
	m.Note = note.String
	m.IsActive = active == 1
	return &m, nil
}

func scanComboMenuRows(rows *sql.Rows) (*model.ComboMenu, error) {
	var m model.ComboMenu
	var price string
	var note sql.NullString
	var active int
	if err := rows.Scan(&m.ID, &m.RestaurantID, &m.Name, &m.WeekStart, &price,
		&m.Unit, &note, &active, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	p, err := decimal.NewFromString(price)
	if err != nil {
		return nil, err
	}
	m.Price = p
	m.Note = note.String
	m.IsActive = active == 1
	return &m, nil
}

func scanComboDay(row *sql.Row) (*model.ComboDay, error) {
	var d model.ComboDay
	var active int
	if err := row.Scan(&d.ID, &d.ComboMenuID, &d.Weekday, &d.ServeDate,
		&d.Dishes, &active, &d.CreatedAt); err != nil {
		return nil, err
	}
	d.IsActive = active == 1
	return &d, nil
}
