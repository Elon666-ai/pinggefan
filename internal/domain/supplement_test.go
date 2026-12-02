package domain

import (
	"testing"
	"time"

	"orderDishBot/internal/model"
)

// sendOrder carries a table through open -> succeeded -> order_sent.
func (f *fixture) sendOrder(t *testing.T, tbl *model.DiningTable) *model.DiningTable {
	t.Helper()
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatalf("标记已下单失败: %v", err)
	}
	fresh, err := f.db.GetDiningTable(tbl.ID)
	if err != nil {
		t.Fatalf("查询餐桌失败: %v", err)
	}
	return fresh
}

// 补餐已下线：发单后不再接受加点。
func TestPlaceSupplementOrderDisabled(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	tbl = f.sendOrder(t, tbl)

	itemsBefore, _ := f.db.ListTableItems(tbl.ID)
	if _, err := f.svc.PlaceSupplementOrder(tbl.ID, f.memberB.ID, f.dishes[1].ID, 2); err == nil {
		t.Error("补餐已下线，发单后不应接受补餐")
	}
	itemsAfter, _ := f.db.ListTableItems(tbl.ID)
	if len(itemsAfter) != len(itemsBefore) {
		t.Errorf("被拒绝的补餐不应写入点单：before=%d after=%d", len(itemsBefore), len(itemsAfter))
	}
}

// 尚未下单（open 等状态）的桌子不接受补餐
func TestPlaceSupplementOrderRejectsNonOrderSentTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.svc.PlaceSupplementOrder(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err == nil {
		t.Error("进行中（open）的餐桌不应走补餐路径")
	}
}

// 已代付/已结算之后不接受补餐
func TestPlaceSupplementOrderRejectsAfterPaid(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	tbl = f.sendOrder(t, tbl)
	f.markServing(t, tbl.ID)
	if _, err := f.svc.PayAndSettle(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.PlaceSupplementOrder(tbl.ID, f.memberB.ID, f.dishes[1].ID, 1); err == nil {
		t.Error("已结算的餐桌不应接受补餐")
	}
}

// /reopen 重开后回到 open 状态走常规点餐，不应处于补餐窗口
func TestReopenReturnsToOpenNotSupplement(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	tbl = f.sendOrder(t, tbl)

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatalf("重开失败: %v", err)
	}

	fresh, err := f.db.GetDiningTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.AcceptingSupplements(time.Now()) {
		t.Error("重开后不应处于补餐窗口")
	}
}
