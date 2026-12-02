package domain

import (
	"testing"

	"github.com/shopspring/decimal"
)

// 核心场景：已下单未结算的桌子，换菜要整单覆盖，不管原来点了几道菜
func TestReorderTableOverwritesEntireOrder(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	// 原本点了两道菜
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[1].ID, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	// 换成只要 1 道菜数量 5
	res, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 5)
	if err != nil {
		t.Fatalf("换菜失败: %v", err)
	}
	if res.ItemName != f.dishes[1].Name {
		t.Errorf("换菜结果的菜名应为 %s，实际 %s", f.dishes[1].Name, res.ItemName)
	}
	if res.Quantity != 5 {
		t.Errorf("换菜后份数应为 5，实际 %d", res.Quantity)
	}

	items, err := f.db.ListUserTableItems(tbl.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("换菜后应只剩 1 条点单，实际 %d 条: %+v", len(items), items)
	}
	if items[0].MenuItemID != f.dishes[1].ID || items[0].Quantity != 5 {
		t.Errorf("点单内容不符，实际 %+v", items[0])
	}
}

// 只有 order_sent 状态可以换菜，进行中（open）的桌子应走普通点餐流程
func TestReorderTableRejectsOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err == nil {
		t.Error("进行中（open）的餐桌不应可用 /reorder")
	}
}

// 已代付（organizer_paid）之后不能再换菜——此时账单可能已生成
func TestReorderTableRejectsAfterPaid(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}
	f.markServing(t, tbl.ID)
	if _, err := f.svc.PayAndSettle(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 1); err == nil {
		t.Error("已结算的餐桌不应可用 /reorder")
	}
}

// 份数必须大于 0
func TestReorderTableRejectsNonPositiveQuantity(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 0); err == nil {
		t.Error("份数为 0 应被拒绝")
	}
	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, -1); err == nil {
		t.Error("负数份数应被拒绝")
	}
}

// 换菜不影响同桌其他人的点单
func TestReorderTableDoesNotAffectOtherMembers(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 3); err != nil {
		t.Fatalf("换菜失败: %v", err)
	}

	bItems, err := f.db.ListUserTableItems(tbl.ID, f.memberB.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bItems) != 1 || bItems[0].MenuItemID != f.dishes[0].ID || bItems[0].Quantity != 2 {
		t.Errorf("成员B 的点单不应受影响，实际 %+v", bItems)
	}
}

// 换菜后 /paid 结算时按最新点单现算价格，不需要额外的"重新计价"步骤
func TestReorderTableThenSettleChargesNewPrice(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil { // 38
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 4); err != nil { // 3*4=12
		t.Fatalf("换菜失败: %v", err)
	}
	f.markServing(t, tbl.ID)

	results, err := f.svc.PayAndSettle(tbl.ID)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("应有 1 笔账单，实际 %d", len(results))
	}
	if got := results[0].Amount.StringFixed(2); got != "12.00" {
		t.Errorf("应按换菜后的新价格结算 12.00，实际 %s", got)
	}
}

// 换菜必须刷新 restaurant_orders 快照，否则 /resend 永远发出换菜前的旧内容
// —— 这是修复前的实际生产事故：换菜后 /resend 发出去的还是旧订单。
func TestReorderTableRefreshesRestaurantOrderSnapshot(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil { // 红烧肉 x1
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	before, err := f.db.ListOrdersByTable(tbl.ID)
	if err != nil || len(before) != 1 {
		t.Fatalf("成团后应已有 1 份订单快照: %v (共 %d 条)", err, len(before))
	}
	if !contains(before[0].SummaryText, f.dishes[0].Name) {
		t.Fatalf("换菜前的快照应包含原菜名 %s，实际:\n%s", f.dishes[0].Name, before[0].SummaryText)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[1].ID, 4); err != nil {
		t.Fatalf("换菜失败: %v", err)
	}

	after, err := f.db.ListOrdersByTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 {
		t.Fatalf("换菜后应新增一条订单快照，共应有 2 条，实际 %d 条", len(after))
	}
	// ListOrdersByTable 按 id 倒序，[0] 即 /resend 会取用的那条
	latest := after[0]
	if contains(latest.SummaryText, f.dishes[0].Name) {
		t.Errorf("最新快照不应再包含换菜前的旧菜名 %s，实际:\n%s", f.dishes[0].Name, latest.SummaryText)
	}
	if !contains(latest.SummaryText, f.dishes[1].Name) {
		t.Errorf("最新快照应包含换菜后的新菜名 %s，实际:\n%s", f.dishes[1].Name, latest.SummaryText)
	}
	if got := latest.TotalAmount.StringFixed(2); got != "12.00" { // 3.00 * 4
		t.Errorf("最新快照金额应为 12.00，实际 %s", got)
	}
}

// 菜品必须属于该桌所在的餐馆
func TestReorderTableRejectsForeignMenuItem(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	// 另开一家餐馆，拿它的菜品 ID 去换菜
	otherRid, err := f.db.CreateRestaurant("另一家餐馆", f.leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherOwner, err := f.db.GetOrCreateUser(uniq()+100, "另一店主")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.ClaimRestaurant(otherRid, otherOwner.ID); err != nil {
		t.Fatal(err)
	}
	otherDishID, err := f.db.AddMenuItem(otherRid, "外店菜", decimal.RequireFromString("10.00"), "份")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, otherDishID, 1); err == nil {
		t.Error("不属于本桌餐馆的菜品应被拒绝")
	}
}
