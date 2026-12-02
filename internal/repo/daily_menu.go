package repo

import (
	"orderDishBot/internal/model"
)

// ListDailyMenuOptions returns a restaurant's dish codes for one weekday and
// meal (lunch/dinner).
func (db *DB) ListDailyMenuOptions(restaurantID int64, weekday int, meal string) ([]model.DailyMenuOption, error) {
	rows, err := db.Query(`SELECT id, restaurant_id, weekday, meal, code, name, kind
		FROM daily_menu_options
		WHERE restaurant_id = ? AND weekday = ? AND meal = ?
		ORDER BY code`, restaurantID, weekday, meal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.DailyMenuOption
	for rows.Next() {
		var o model.DailyMenuOption
		if err := rows.Scan(&o.ID, &o.RestaurantID, &o.Weekday, &o.Meal,
			&o.Code, &o.Name, &o.Kind); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// HasDailyMenuOptions reports whether a restaurant uses the rotating daily
// dish selection model.
func (db *DB) HasDailyMenuOptions(restaurantID int64) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM daily_menu_options WHERE restaurant_id = ?`,
		restaurantID).Scan(&n)
	return n > 0, err
}
