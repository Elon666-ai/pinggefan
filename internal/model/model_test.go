package model

import (
	"testing"
	"time"
)

// 补餐功能已下线：任何状态、任何时候都不接受补餐。
func TestAcceptingSupplementsDisabled(t *testing.T) {
	now := time.Date(2026, 8, 28, 8, 0, 0, 0, time.Local)
	future := time.Date(2026, 8, 28, 9, 0, 0, 0, time.Local)
	past := now.Add(-time.Hour)

	cases := []struct {
		name   string
		status TableStatus
		dl     *time.Time
	}{
		{"order_sent 未到截止", TableOrderSent, &future},
		{"order_sent 已过截止", TableOrderSent, &past},
		{"order_sent 无截止", TableOrderSent, nil},
		{"supplement 未到截止", TableSupplement, &future},
		{"supplement 已过截止", TableSupplement, &past},
		{"serving", TableServing, &future},
		{"open", TableOpen, &future},
	}
	for _, c := range cases {
		tbl := &DiningTable{Status: c.status, SupplementDeadline: c.dl}
		if tbl.AcceptingSupplements(now) {
			t.Errorf("%s: 补餐已停用，应为 false", c.name)
		}
	}
}

func timePtr(t time.Time) *time.Time { return &t }
