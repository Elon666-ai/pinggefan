package domain

import (
	"fmt"
	"strings"

	"orderDishBot/internal/repo"
)

// DailySetRequirement returns how many meat and veg dishes a set meal needs.
func DailySetRequirement(name string) (meat, veg int, ok bool) {
	switch {
	case strings.Contains(name, "两荤一素"):
		return 2, 1, true
	case strings.Contains(name, "两荤两素"):
		return 2, 2, true
	case strings.Contains(name, "三荤一素"):
		return 3, 1, true
	default:
		return 0, 0, false
	}
}

// FormatDailySelections renders the per-member set + dish-code lines for a
// rotating daily menu order. It is appended to the normal restaurant order
// text so the kitchen knows exactly which dishes each diner chose.
func FormatDailySelections(items []repo.TableItemDetail) string {
	var b strings.Builder
	for _, it := range items {
		note := strings.TrimSpace(it.Note)
		if note == "" {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\n\n菜码明细：")
		}
		fmt.Fprintf(&b, "\n  %s：%s ×%d  菜码：%s",
			it.DisplayName, it.MenuItemName, it.Quantity, note)
	}
	return b.String()
}
