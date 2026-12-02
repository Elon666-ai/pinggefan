package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/repo"
)

func item(userID int64, name string, price string, qty int64) repo.TableItemDetail {
	return repo.TableItemDetail{
		UserID:       userID,
		DisplayName:  "u" + string(rune('0'+userID)),
		MenuItemID:   int64(len(name)),
		MenuItemName: name,
		Price:        decimal.RequireFromString(price),
		Unit:         "份",
		Quantity:     qty,
	}
}

func TestBuildSummaryTotals(t *testing.T) {
	items := []repo.TableItemDetail{
		item(1, "红烧肉", "38.00", 2),
		item(1, "米饭", "3.00", 1),
		item(2, "红烧肉", "38.00", 1),
	}

	dishes, persons, grand, qty := BuildSummary(items)

	if qty != 4 {
		t.Errorf("总份数应为 4，实际 %d", qty)
	}
	if got := grand.StringFixed(2); got != "117.00" {
		t.Errorf("总金额应为 117.00，实际 %s", got)
	}
	if len(dishes) != 2 {
		t.Fatalf("应有 2 种菜品，实际 %d", len(dishes))
	}
	// 红烧肉 across both people: 2 + 1 = 3
	for _, d := range dishes {
		if d.Name == "红烧肉" && d.Quantity != 3 {
			t.Errorf("红烧肉应为 3 份，实际 %d", d.Quantity)
		}
	}
	if len(persons) != 2 {
		t.Fatalf("应有 2 位点餐人，实际 %d", len(persons))
	}
	for _, p := range persons {
		if p.UserID == 1 && p.Total.StringFixed(2) != "79.00" {
			t.Errorf("用户1 小计应为 79.00，实际 %s", p.Total.StringFixed(2))
		}
		if p.UserID == 2 && p.Total.StringFixed(2) != "38.00" {
			t.Errorf("用户2 小计应为 38.00，实际 %s", p.Total.StringFixed(2))
		}
	}
}

func TestBuildSummaryEmpty(t *testing.T) {
	dishes, persons, grand, qty := BuildSummary(nil)
	if len(dishes) != 0 || len(persons) != 0 || qty != 0 {
		t.Error("空输入应返回空结果")
	}
	if !grand.IsZero() {
		t.Errorf("空输入总额应为 0，实际 %s", grand)
	}
}

func TestMealPeriod(t *testing.T) {
	cases := []struct {
		hour int
		want string
	}{
		{8, "早餐"}, {9, "早餐"},
		{10, "午餐"}, {12, "午餐"}, {14, "午餐"},
		{15, "晚餐"}, {19, "晚餐"},
	}
	for _, c := range cases {
		got := MealPeriod(time.Date(2026, 8, 27, c.hour, 0, 0, 0, time.Local))
		if got != c.want {
			t.Errorf("%d 点应为 %s，实际 %s", c.hour, c.want, got)
		}
	}
}

func TestTableName(t *testing.T) {
	at := time.Date(2026, 8, 27, 12, 30, 0, 0, time.Local)
	got := TableName(at, "张三")
	want := "2026/8/27午餐_张三"
	if got != want {
		t.Errorf("餐桌名应为 %s，实际 %s", want, got)
	}
}

func TestDefaultTableName(t *testing.T) {
	at := time.Date(2026, 8, 27, 20, 0, 0, 0, time.Local)
	got := DefaultTableName(at)
	want := "2026-08-28午餐"
	if got != want {
		t.Errorf("默认餐桌名应为 %s，实际 %s", want, got)
	}
}

// 跨月末应正确进位到下个月，而不是拼出 2026-08-32 这种非法日期
func TestDefaultTableNameCrossesMonthBoundary(t *testing.T) {
	at := time.Date(2026, 8, 31, 20, 0, 0, 0, time.Local)
	got := DefaultTableName(at)
	want := "2026-09-01午餐"
	if got != want {
		t.Errorf("默认餐桌名应为 %s，实际 %s", want, got)
	}
}

// 发单时间通常在晚上，补餐截止应落在次日上午 9:00
func TestSupplementDeadlineFor(t *testing.T) {
	sentAt := time.Date(2026, 8, 27, 20, 30, 0, 0, time.Local)
	got := SupplementDeadlineFor(sentAt, DefaultSupplementCutoffMinutes)
	want := time.Date(2026, 8, 28, 9, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Errorf("补餐截止应为 %s，实际 %s", want, got)
	}
}

// 自定义补餐截止（12:30）：晚于当日截止则顺延次日，早于则落回当天。
func TestSupplementDeadlineForCustomCutoff(t *testing.T) {
	late := time.Date(2026, 8, 27, 20, 30, 0, 0, time.Local)
	if got := SupplementDeadlineFor(late, 12*60+30); !got.Equal(time.Date(2026, 8, 28, 12, 30, 0, 0, time.Local)) {
		t.Errorf("晚于当日截止应顺延次日 12:30，实际 %s", got)
	}
	early := time.Date(2026, 8, 27, 8, 0, 0, 0, time.Local)
	if got := SupplementDeadlineFor(early, 12*60+30); !got.Equal(time.Date(2026, 8, 27, 12, 30, 0, 0, time.Local)) {
		t.Errorf("早于当日截止应落在当天 12:30，实际 %s", got)
	}
}

// 发单发生在凌晨（例如次日午餐提前下单）时同样跨到下一个日历日的 9:00，
// 不会因为时分早于 9 点就落回同一天。
func TestSupplementDeadlineForCrossesMonthBoundary(t *testing.T) {
	sentAt := time.Date(2026, 8, 31, 23, 0, 0, 0, time.Local)
	got := SupplementDeadlineFor(sentAt, DefaultSupplementCutoffMinutes)
	want := time.Date(2026, 9, 1, 9, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Errorf("补餐截止应为 %s，实际 %s", want, got)
	}
}
