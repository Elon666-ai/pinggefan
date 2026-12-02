package domain

import (
	"testing"
	"time"

	"orderDishBot/internal/model"
)

// openTableInChat mirrors fixture.openTable but reuses an existing chat, so
// tests can put two tables in the same group — the exact situation that
// caused /paid to charge the wrong round in production.
func (f *fixture) openTableInChat(t *testing.T, chatID, minQty int64) *model.DiningTable {
	t.Helper()
	tbl := &model.DiningTable{
		Name:            TableName(time.Now(), f.leader.DisplayName),
		ChatID:          chatID,
		LeaderUserID:    f.leader.ID,
		RestaurantID:    f.restaurant.ID,
		MinQuantity:     minQty,
		Deadline:        time.Now().Add(time.Hour),
		DeliveryAddress: "公司前台",
		ContactName:     "张三",
	}
	id, err := f.db.CreateDiningTable(tbl)
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	got, err := f.db.GetDiningTable(id)
	if err != nil {
		t.Fatalf("查询餐桌失败: %v", err)
	}
	return got
}

// 事故复现：同一个群里，旧桌已经成团发单待代付，团主此时又开了新桌收单。
// /paid 必须精确命中那桌 order_sent 的旧桌，而不是"群里最新的一桌"。
func TestPayAndSettleTargetsOrderSentTableNotLatest(t *testing.T) {
	f := setupFixture(t)
	chat, err := f.db.GetOrCreateChat(-uniq(), "测试群")
	if err != nil {
		t.Fatal(err)
	}

	// 旧桌：成团、发单，等待代付
	oldTbl := f.openTableInChat(t, chat.ID, 1)
	if _, err := f.db.UpsertTableItem(oldTbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(oldTbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(oldTbl.ID); err != nil {
		t.Fatal(err)
	}
	f.markServing(t, oldTbl.ID)

	// 新桌：在同一个群又开了一桌，还在收单中——这是 "最新一桌" 但不该被 /paid
	newTbl := f.openTableInChat(t, chat.ID, 5)
	if _, err := f.db.UpsertTableItem(newTbl.ID, f.memberB.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}

	// 模拟 handlePaid 的定位逻辑：必须找到 order_sent 的旧桌
	payable, err := f.db.GetPayableTableByChat(chat.ID)
	if err != nil {
		t.Fatalf("应能找到待代付的旧桌: %v", err)
	}
	if payable.ID != oldTbl.ID {
		t.Fatalf("GetPayableTableByChat 应返回旧桌 #%d，实际返回 #%d（新桌）", oldTbl.ID, payable.ID)
	}

	results, err := f.svc.PayAndSettle(payable.ID)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if len(results) != 1 || results[0].UserID != f.memberA.ID {
		t.Fatalf("应只结算旧桌成员A，实际 %+v", results)
	}

	// 新桌必须原封不动，仍在收单中，未被误扣款
	fresh, _ := f.db.GetDiningTable(newTbl.ID)
	if fresh.Status != model.TableOpen {
		t.Errorf("新桌不应被 /paid 影响，状态应仍为 open，实际 %s", fresh.Status)
	}
	newBills, err := f.db.ListBillsByTable(newTbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(newBills) != 0 {
		t.Errorf("新桌不应产生账单，实际 %d 条", len(newBills))
	}
}

// 未曾发单（open/succeeded 等）的桌子不能被 /paid，哪怕手上点单已经有人下单
func TestPayAndSettleRejectsTableNeverSent(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.PayAndSettle(tbl.ID); err == nil {
		t.Error("从未发单（仍是 open）的餐桌不应可被 /paid 结算")
	}

	fresh, _ := f.db.GetDiningTable(tbl.ID)
	if fresh.Status != model.TableOpen {
		t.Errorf("被拒绝的 /paid 不应改变桌子状态，实际 %s", fresh.Status)
	}
	bills, _ := f.db.ListBillsByTable(tbl.ID)
	if len(bills) != 0 {
		t.Errorf("被拒绝的 /paid 不应产生账单，实际 %d 条", len(bills))
	}
}

// 重复 /paid 不应重复扣款：第二次调用时状态已经是 organizer_paid，
// MarkOrganizerPaid 的 WHERE status='serving' 会让它原子失败
func TestPayAndSettleTwiceIsRejected(t *testing.T) {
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
		t.Fatalf("首次 /paid 应成功: %v", err)
	}
	wallet, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	balanceAfterFirst := wallet.Balance

	if _, err := f.svc.PayAndSettle(tbl.ID); err == nil {
		t.Error("重复 /paid 应被拒绝")
	}
	wallet, _ = f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if !wallet.Balance.Equal(balanceAfterFirst) {
		t.Errorf("重复 /paid 不应改变余额：首次后 %s，二次后 %s", balanceAfterFirst, wallet.Balance)
	}
}
