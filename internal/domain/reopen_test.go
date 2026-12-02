package domain

import (
	"testing"
	"time"

	"orderDishBot/internal/model"
)

// 流团重开后，原有点餐必须原封不动
func TestReopenKeepsOrders(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10) // 门槛 10，注定流团

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[1].ID, 1); err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	if res.Succeeded {
		t.Fatal("前置条件：应为流团")
	}

	newDeadline := time.Now().Add(2 * time.Hour)
	rr, err := f.svc.ReopenTable(tbl.ID, newDeadline, 0)
	if err != nil {
		t.Fatalf("重开失败: %v", err)
	}

	if rr.Table.Status != model.TableOpen {
		t.Errorf("重开后状态应为 open，实际 %s", rr.Table.Status)
	}
	if rr.KeptQty != 3 {
		t.Errorf("应保留 3 份点餐，实际 %d", rr.KeptQty)
	}
	if rr.People != 2 {
		t.Errorf("应保留 2 人点餐，实际 %d", rr.People)
	}
	if rr.MinQuantity != 10 {
		t.Errorf("未指定新门槛时应沿用原值 10，实际 %d", rr.MinQuantity)
	}
	if rr.Remaining != 7 {
		t.Errorf("应还差 7 份，实际 %d", rr.Remaining)
	}

	// 点单数据真的还在
	items, err := f.db.ListTableItems(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Errorf("点单记录应保留 2 条，实际 %d", len(items))
	}
	// closed_at 应被清空，否则看起来像是已结束
	if rr.Table.ClosedAt != nil {
		t.Error("重开后 closed_at 应清空")
	}
}

// 可以顺便降低门槛，让原有点餐直接达标
func TestReopenCanLowerThreshold(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	rr, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 3)
	if err != nil {
		t.Fatalf("重开失败: %v", err)
	}
	if rr.MinQuantity != 3 {
		t.Errorf("门槛应降为 3，实际 %d", rr.MinQuantity)
	}
	if rr.Remaining != 0 {
		t.Errorf("已点 3 份达到新门槛，不应还差，实际 %d", rr.Remaining)
	}

	// 重开后应能正常结算成团
	fresh, _ := f.db.GetDiningTable(tbl.ID)
	res, err := f.svc.EvaluateTable(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Succeeded {
		t.Error("降低门槛后应能成团")
	}
}

// 进行中（还没判定）的桌不能重开——重开是给「已经有结果」的桌用的
func TestReopenRejectsOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err == nil {
		t.Error("进行中的餐桌不应可重开")
	}
}

// 已成团但还没代付的桌也能重开：常见场景是店主反馈某道菜缺货，
// 团主需要重开让成员改单，再重新结算
func TestReopenAllowsSucceededTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Succeeded {
		t.Fatal("前置条件：应已成团")
	}

	rr, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatalf("已成团但未代付的餐桌应可重开: %v", err)
	}
	if rr.Table.Status != model.TableOpen {
		t.Errorf("重开后状态应为 open，实际 %s", rr.Table.Status)
	}
	if rr.PreviousStatus != model.TableSucceeded {
		t.Errorf("PreviousStatus 应记录重开前的状态 succeeded，实际 %s", rr.PreviousStatus)
	}
}

// 订单已发给店主（order_sent）的桌同样可重开：这是「下单后店主反馈缺货」
// 的典型场景——订单已经送达，但代付/结算还没发生
func TestReopenAllowsOrderSentTable(t *testing.T) {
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
	tbl, _ = f.db.GetDiningTable(tbl.ID)
	if tbl.Status != model.TableOrderSent {
		t.Fatalf("前置条件：应为 order_sent，实际 %s", tbl.Status)
	}

	rr, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatalf("已发单但未代付的餐桌应可重开: %v", err)
	}
	if rr.PreviousStatus != model.TableOrderSent {
		t.Errorf("PreviousStatus 应记录重开前的状态 order_sent，实际 %s", rr.PreviousStatus)
	}
}

// 一旦代付（钱已经扣了），就不能再重开——只能走退款
func TestReopenRejectsPaidTable(t *testing.T) {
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
	tbl, _ = f.db.GetDiningTable(tbl.ID)
	if _, err := f.svc.SettleTable(tbl); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err == nil {
		t.Error("已结算（钱已扣）的餐桌不应可重开")
	}
}

// 团主主动取消的桌不该被重开顺带复活——那是另一个决定
func TestReopenRejectsCancelledTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if err := f.db.SetTableStatus(tbl.ID, model.TableCancelled, "cancelled_at"); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err == nil {
		t.Error("已取消的餐桌不应可重开")
	}
}

func TestReopenRejectsPastDeadline(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(-time.Minute), 0); err == nil {
		t.Error("过去的截止时间应被拒绝")
	}
}

// 重开后可继续加点，与原有点餐累加
func TestReopenAllowsMoreOrders(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}

	// 新成员加入
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[0].ID, 3); err != nil {
		t.Fatal(err)
	}
	fresh, _ := f.db.GetDiningTable(tbl.ID)
	res, err := f.svc.EvaluateTable(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalQty != 5 {
		t.Errorf("应累计 5 份（2 原有 + 3 新增），实际 %d", res.TotalQty)
	}
	if !res.Succeeded {
		t.Error("达到门槛应成团")
	}
}

// 重复重开不应把已经开着的桌再动一次
func TestReopenTwiceIsRejected(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(2*time.Hour), 0); err == nil {
		t.Error("已经重开的桌不应再次重开")
	}
}
