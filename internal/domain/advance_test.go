package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func TestAdvanceAvailableWeeks(t *testing.T) {
	loc := time.Local
	cases := []struct {
		name        string
		now         time.Time
		wantAllow   bool
		wantDefault string
	}{
		{"monday", time.Date(2026, 10, 19, 10, 0, 0, 0, loc), false, "2026-10-19"},
		{"thursday", time.Date(2026, 10, 22, 10, 0, 0, 0, loc), false, "2026-10-19"},
		{"friday", time.Date(2026, 10, 23, 10, 0, 0, 0, loc), true, "2026-10-26"},
		{"saturday", time.Date(2026, 10, 24, 10, 0, 0, 0, loc), true, "2026-10-26"},
		{"sunday", time.Date(2026, 10, 25, 10, 0, 0, 0, loc), true, "2026-10-26"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, allow := AdvanceAvailableWeeks(tc.now)
			if allow != tc.wantAllow {
				t.Errorf("allowNext = %v, want %v", allow, tc.wantAllow)
			}
			got := DefaultAdvanceWeekStart(tc.now)
			if got.Format("2006-01-02") != tc.wantDefault {
				t.Errorf("default week = %s, want %s", got.Format("2006-01-02"), tc.wantDefault)
			}
		})
	}
}

func TestAllowAdvanceWeekStart(t *testing.T) {
	loc := time.Local
	monday := time.Date(2026, 10, 19, 0, 0, 0, 0, loc)
	next := monday.AddDate(0, 0, 7)

	if !AllowAdvanceWeekStart(monday, time.Date(2026, 10, 22, 10, 0, 0, 0, loc)) {
		t.Error("周四应允许本周")
	}
	if AllowAdvanceWeekStart(next, time.Date(2026, 10, 22, 10, 0, 0, 0, loc)) {
		t.Error("周四不应允许下周")
	}
	if !AllowAdvanceWeekStart(next, time.Date(2026, 10, 23, 10, 0, 0, 0, loc)) {
		t.Error("周五应允许下周")
	}
	if AllowAdvanceWeekStart(monday, time.Date(2026, 10, 23, 10, 0, 0, 0, loc)) {
		t.Error("周五本周已无剩余工作日，不应允许本周")
	}
}

func TestTableServeDateFallsBackToDeadline(t *testing.T) {
	deadline := time.Date(2026, 10, 26, 9, 0, 0, 0, time.Local)
	tbl := &model.DiningTable{Deadline: deadline}
	if got := TableServeDate(tbl); !got.Equal(time.Date(2026, 10, 26, 0, 0, 0, 0, time.Local)) {
		t.Errorf("serve date = %v, want 2026-10-26", got)
	}
	serve := time.Date(2026, 10, 27, 0, 0, 0, 0, time.Local)
	tbl.ServeDate = &serve
	if got := TableServeDate(tbl); !got.Equal(serve) {
		t.Errorf("serve date = %v, want %v", got, serve)
	}
}

// nextWeekday returns the nearest future weekday and its week's Monday.
func nextWeekday(now time.Time) (time.Time, time.Time) {
	d := dateOnly(now).AddDate(0, 0, 1)
	for d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		d = d.AddDate(0, 0, 1)
	}
	return d, WeekStartOf(d)
}

func advanceChat(t *testing.T, f *fixture) *model.Chat {
	t.Helper()
	chat, err := f.db.CreatePlatformChat("提前点餐测试团", f.leader.ID, f.leader.ID, "")
	if err != nil {
		t.Fatalf("创建团失败: %v", err)
	}
	if err := f.db.AddChatMember(chat.ID, f.memberA.ID, "member"); err != nil {
		t.Fatalf("添加成员失败: %v", err)
	}
	return chat
}

func topup(t *testing.T, f *fixture, amount string) {
	t.Helper()
	w, err := f.db.GetOrCreateWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatalf("创建钱包失败: %v", err)
	}
	if _, _, err := f.db.ApplyWalletChange(w.ID, model.TxTopup,
		decimal.RequireFromString(amount), model.RefManual, nil, f.leader.ID, "测试充值"); err != nil {
		t.Fatalf("充值失败: %v", err)
	}
}

func TestSaveAdvancePlanRequiresBalance(t *testing.T) {
	f := setupFixture(t)
	chat := advanceChat(t, f)
	serveDate, weekStart := nextWeekday(time.Now())

	in := AdvancePlanInput{
		UserID: f.memberA.ID, ChatID: chat.ID, RestaurantID: f.restaurant.ID,
		WeekStart: weekStart, Authorize: true,
		Days: []AdvanceDayInput{{
			ServeDate: serveDate,
			Items:     []AdvanceItemInput{{MenuItemID: f.dishes[0].ID, Quantity: 1}},
		}},
	}
	if _, err := f.svc.SaveAdvancePlan(in); err == nil {
		t.Fatal("余额为 0 时应拒绝保存")
	}

	topup(t, f, "100.00")
	if _, err := f.svc.SaveAdvancePlan(in); err != nil {
		t.Fatalf("充值后应允许保存: %v", err)
	}
}

func TestOpenTablePlacesAdvanceOrderAndIsIdempotent(t *testing.T) {
	f := setupFixture(t)
	chat := advanceChat(t, f)
	topup(t, f, "100.00")
	serveDate, weekStart := nextWeekday(time.Now())

	if _, err := f.svc.SaveAdvancePlan(AdvancePlanInput{
		UserID: f.memberA.ID, ChatID: chat.ID, RestaurantID: f.restaurant.ID,
		WeekStart: weekStart, Authorize: true,
		Days: []AdvanceDayInput{{
			ServeDate: serveDate,
			Items:     []AdvanceItemInput{{MenuItemID: f.dishes[0].ID, Quantity: 2}},
		}},
	}); err != nil {
		t.Fatalf("保存计划失败: %v", err)
	}

	tbl, err := f.svc.OpenTable(OpenTableInput{
		ChatID: chat.ID, LeaderUserID: f.leader.ID, RestaurantID: f.restaurant.ID,
		MinQuantity: 1, Deadline: time.Now().Add(time.Hour), ServeDate: serveDate,
	})
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	items, err := f.db.ListUserTableItems(tbl.ID, f.memberA.ID)
	if err != nil || len(items) != 1 || items[0].Quantity != 2 {
		t.Fatalf("自动落单结果不正确: %+v, err=%v", items, err)
	}

	// 再次触发不应重复写入。
	if _, err := f.svc.ApplyAdvanceOrders(tbl); err != nil {
		t.Fatalf("重复触发失败: %v", err)
	}
	items, _ = f.db.ListUserTableItems(tbl.ID, f.memberA.ID)
	if len(items) != 1 || items[0].Quantity != 2 {
		t.Fatalf("重复触发后份数应仍为 2: %+v", items)
	}
}

func TestAdvanceOrderFailsWhenBalanceDropsThenRetrySucceeds(t *testing.T) {
	f := setupFixture(t)
	chat := advanceChat(t, f)
	topup(t, f, "100.00")
	serveDate, weekStart := nextWeekday(time.Now())

	view, err := f.svc.SaveAdvancePlan(AdvancePlanInput{
		UserID: f.memberA.ID, ChatID: chat.ID, RestaurantID: f.restaurant.ID,
		WeekStart: weekStart, Authorize: true,
		Days: []AdvanceDayInput{{
			ServeDate: serveDate,
			Items:     []AdvanceItemInput{{MenuItemID: f.dishes[0].ID, Quantity: 2}},
		}},
	})
	if err != nil {
		t.Fatalf("保存计划失败: %v", err)
	}

	// 模拟期间消费，余额低于待落单金额。
	w, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if _, _, err := f.db.ApplyWalletChange(w.ID, model.TxConsume,
		decimal.RequireFromString("-90.00"), model.RefManual, nil, f.leader.ID, "测试消费"); err != nil {
		t.Fatalf("扣款失败: %v", err)
	}

	tbl, err := f.svc.OpenTable(OpenTableInput{
		ChatID: chat.ID, LeaderUserID: f.leader.ID, RestaurantID: f.restaurant.ID,
		MinQuantity: 1, Deadline: time.Now().Add(time.Hour), ServeDate: serveDate,
	})
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	if items, _ := f.db.ListUserTableItems(tbl.ID, f.memberA.ID); len(items) != 0 {
		t.Fatalf("余额不足时不应落单: %+v", items)
	}

	plan, err := f.db.GetAdvancePlanByID(view.Plan.ID)
	if err != nil || len(plan.Days) != 1 || plan.Days[0].Status != model.AdvanceDayFailed {
		t.Fatalf("当天应为 failed: %+v, err=%v", plan, err)
	}
	dayID := plan.Days[0].ID

	topup(t, f, "200.00")
	if err := f.svc.RetryAdvanceDay(dayID, f.memberA.ID); err != nil {
		t.Fatalf("充值后重试失败: %v", err)
	}
	items, _ := f.db.ListUserTableItems(tbl.ID, f.memberA.ID)
	if len(items) != 1 || items[0].Quantity != 2 {
		t.Fatalf("重试后应落单 2 份: %+v", items)
	}
}
