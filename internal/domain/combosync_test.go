package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// setupCombo 在 fixture 的餐馆下建一周盒饭
func setupCombo(t *testing.T, f *fixture) int64 {
	t.Helper()
	parsed, err := ParseComboFile(sampleCombo)
	if err != nil {
		t.Fatal(err)
	}
	weekStart, _ := time.ParseInLocation("2006-01-02", "2026-08-31", time.Local)
	m := BuildComboMenu(f.restaurant.ID, "测试盒饭", weekStart,
		decimal.RequireFromString("260.00"), parsed)

	id, err := f.db.UpsertComboMenu(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.ReplaceComboDays(id, m.Days); err != nil {
		t.Fatal(err)
	}
	return id
}

// 盒饭在菜单里是单一条目，排在最前
func TestSyncComboAddsSingleEntry(t *testing.T) {
	f := setupFixture(t)
	comboID := setupCombo(t, f)

	before, _ := f.db.ListMenuItems(f.restaurant.ID)
	if len(before) != 2 {
		t.Fatalf("前置条件应有 2 道菜，实际 %d", len(before))
	}

	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatalf("同步失败: %v", err)
	}

	after, err := f.db.ListMenuItems(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3 {
		t.Fatalf("应共 3 条（1 盒饭 + 2 原菜），实际 %d", len(after))
	}
	if after[0].Name != ComboItemLabel {
		t.Errorf("首条应为「%s」，实际 %q", ComboItemLabel, after[0].Name)
	}
	if after[0].Seq != 1 {
		t.Errorf("盒饭 seq 应为 1，实际 %d", after[0].Seq)
	}
	if after[0].Price.StringFixed(2) != "260.00" {
		t.Errorf("盒饭单价应为 260.00，实际 %s", after[0].Price)
	}
	// 原有菜品整体后移，不能丢
	for i := 1; i < 3; i++ {
		if after[i].Name == ComboItemLabel {
			t.Errorf("第 %d 条不应是盒饭", i+1)
		}
	}
}

// 重复同步不应新增条目，也不应把原菜越推越后
func TestSyncComboIsIdempotent(t *testing.T) {
	f := setupFixture(t)
	comboID := setupCombo(t, f)

	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatal(err)
	}
	first, _ := f.db.ListMenuItems(f.restaurant.ID)

	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatal(err)
	}
	second, _ := f.db.ListMenuItems(f.restaurant.ID)

	if len(second) != len(first) {
		t.Errorf("重复同步不应改变条目数：%d -> %d", len(first), len(second))
	}
	for i := range first {
		if first[i].Seq != second[i].Seq || first[i].Name != second[i].Name {
			t.Errorf("第 %d 条发生变化：%s(seq=%d) -> %s(seq=%d)",
				i+1, first[i].Name, first[i].Seq, second[i].Name, second[i].Seq)
		}
	}
}

func TestSyncComboUpdatesPrice(t *testing.T) {
	f := setupFixture(t)
	comboID := setupCombo(t, f)

	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatal(err)
	}
	if err := f.db.UpdateComboPrice(comboID, decimal.RequireFromString("300.00")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatal(err)
	}

	item, err := f.db.FindMenuItemByExactName(f.restaurant.ID, ComboItemLabel)
	if err != nil {
		t.Fatal(err)
	}
	if item.Price.StringFixed(2) != "300.00" {
		t.Errorf("价格应更新为 300.00，实际 %s", item.Price)
	}
}

// 盒饭作为普通菜品可被点单并正常结算
func TestOrderComboFromMenu(t *testing.T) {
	f := setupFixture(t)
	comboID := setupCombo(t, f)
	if _, err := f.svc.SyncComboToMenu(comboID); err != nil {
		t.Fatal(err)
	}

	item, err := f.db.FindMenuItemByExactName(f.restaurant.ID, ComboItemLabel)
	if err != nil {
		t.Fatalf("盒饭应可按名精确查到: %v", err)
	}

	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, item.ID, 2); err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.GrandTotal.StringFixed(2); got != "520.00" {
		t.Errorf("2 份盒饭应为 520.00，实际 %s", got)
	}
}

var _ = model.MenuItem{}
