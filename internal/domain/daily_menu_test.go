package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

func TestFormatDailySelections(t *testing.T) {
	text := FormatDailySelections([]repo.TableItemDetail{
		{DisplayName: "张三", MenuItemName: "两荤一素", Quantity: 1, Note: "A,C,D"},
		{DisplayName: "李四", MenuItemName: "两荤两素", Quantity: 2, Note: "B,D,E,F"},
	})
	if !strings.Contains(text, "张三") || !strings.Contains(text, "菜码：A,C,D") {
		t.Errorf("missing 张三 selection: %s", text)
	}
	if !strings.Contains(text, "李四") || !strings.Contains(text, "×2") {
		t.Errorf("missing 李四 selection: %s", text)
	}
}

func TestPlaceOrderWithDailyMenuNote(t *testing.T) {
	f := setupFixture(t)
	itemID, err := f.db.AddMenuItem(f.restaurant.ID, "两荤一素",
		decimal.RequireFromString("230.00"), "份")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := f.db.GetOrCreateChat(-uniq(), "每日菜单测试")
	if err != nil {
		t.Fatal(err)
	}
	serve := dateOnly(time.Now()).AddDate(0, 0, 1)
	tbl := &model.DiningTable{
		Name: "每日菜单测试桌", ChatID: chat.ID, LeaderUserID: f.leader.ID,
		RestaurantID: f.restaurant.ID, MinQuantity: 1,
		Deadline: time.Now().Add(time.Hour), ServeDate: &serve, MealType: model.MealLunch,
	}
	tableID, err := f.db.CreateDiningTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	weekday := int(serve.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	if _, err := f.db.Exec(`INSERT INTO daily_menu_options
		(restaurant_id, weekday, meal, code, name, kind) VALUES
		(?, ?, 'lunch', 'A', '荤菜A', 'meat'),
		(?, ?, 'lunch', 'B', '荤菜B', 'meat'),
		(?, ?, 'lunch', 'C', '素菜C', 'veg')`,
		f.restaurant.ID, weekday, f.restaurant.ID, weekday, f.restaurant.ID, weekday); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.PlaceOrderWithNote(tableID, f.memberA.ID, itemID, 1, "A,B,C"); err != nil {
		t.Fatalf("有效菜码应点餐成功: %v", err)
	}
	items, err := f.db.ListUserTableItems(tableID, f.memberA.ID)
	if err != nil || len(items) != 1 || items[0].Note != "A,B,C" {
		t.Fatalf("菜码备注未保存: %+v, err=%v", items, err)
	}

	if _, err := f.svc.PlaceOrderWithNote(tableID, f.memberA.ID, itemID, 1, "A,B"); err == nil {
		t.Fatal("两荤一素只选 2 个菜应被拒绝")
	}
}
