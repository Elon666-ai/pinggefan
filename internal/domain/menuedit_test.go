package domain

import (
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// 店主下架菜品后，已点该菜的成员仍须正常结算——
// 下架只影响「能否新点」，不影响既有点单的收款。
func TestRemovedDishStillSettles(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	// 成员点了一份红烧肉
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}

	// 店主随后把这道菜下架
	if err := f.db.DeactivateMenuItem(f.dishes[0].ID); err != nil {
		t.Fatalf("下架失败: %v", err)
	}

	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if !res.Succeeded {
		t.Fatal("已点 1 份应达标")
	}
	if got := res.GrandTotal.StringFixed(2); got != "38.00" {
		t.Errorf("下架不应影响已点单金额，期望 38.00，实际 %s", got)
	}

	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}
	f.markServing(t, tbl.ID)
	tbl, _ = f.db.GetDiningTable(tbl.ID)

	bills, err := f.svc.SettleTable(tbl)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if len(bills) != 1 {
		t.Fatalf("应生成 1 份账单，实际 %d", len(bills))
	}
	if got := bills[0].Amount.StringFixed(2); got != "38.00" {
		t.Errorf("账单金额应为 38.00，实际 %s", got)
	}

	// 下架的菜不应再出现在可点菜单里
	active, err := f.db.ListMenuItems(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range active {
		if it.ID == f.dishes[0].ID {
			t.Error("下架的菜品不应出现在在售菜单中")
		}
	}
}

// 改价影响进行中的餐桌：结算读实时价格，这是已知且已向店主提示的行为
func TestPriceChangeAffectsOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	// 原价 38，改为 50
	if err := f.db.UpdateMenuItemPrice(f.dishes[0].ID, decimal.RequireFromString("50.00")); err != nil {
		t.Fatalf("改价失败: %v", err)
	}

	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.GrandTotal.StringFixed(2); got != "50.00" {
		t.Errorf("结算应按最新价格 50.00，实际 %s", got)
	}
}

func TestUpdateMenuItemFields(t *testing.T) {
	f := setupFixture(t)
	id := f.dishes[0].ID

	err := f.db.UpdateMenuItem(id, "新菜名", decimal.RequireFromString("99.50"), "碗")
	if err != nil {
		t.Fatalf("修改失败: %v", err)
	}
	got, err := f.db.GetMenuItem(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "新菜名" {
		t.Errorf("菜名应更新，实际 %s", got.Name)
	}
	if got.Price.StringFixed(2) != "99.50" {
		t.Errorf("价格应更新，实际 %s", got.Price)
	}
	if got.Unit != "碗" {
		t.Errorf("单位应更新，实际 %s", got.Unit)
	}
}

func TestRemoveAndRestoreItem(t *testing.T) {
	f := setupFixture(t)
	id := f.dishes[0].ID

	if err := f.db.DeactivateMenuItem(id); err != nil {
		t.Fatal(err)
	}
	inactive, err := f.db.ListInactiveMenuItems(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range inactive {
		if it.ID == id {
			found = true
		}
	}
	if !found {
		t.Error("下架后应出现在已下架列表中")
	}

	if err := f.db.ReactivateMenuItem(id); err != nil {
		t.Fatal(err)
	}
	item, err := f.db.GetMenuItem(id)
	if err != nil {
		t.Fatal(err)
	}
	if !item.IsActive {
		t.Error("恢复后应为在售状态")
	}
}

var _ = model.MenuItem{}
