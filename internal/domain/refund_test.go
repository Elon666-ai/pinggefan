package domain

import (
	"testing"

	"orderDishBot/internal/model"
)

func settleOne(t *testing.T, f *fixture, qty int64) *model.DiningTable {
	t.Helper()
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, qty); err != nil {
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
	fresh, _ := f.db.GetDiningTable(tbl.ID)
	return fresh
}

// 事故订正的核心场景：退款把钱还回去，账单标记为已退，桌子转为已取消
func TestRefundTableReversesSettlement(t *testing.T) {
	f := setupFixture(t)
	tbl := settleOne(t, f, 1) // 1 份红烧肉(38)

	wallet, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	balanceBeforeRefund := wallet.Balance // 已被扣成负数

	results, err := f.svc.RefundTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("退款失败: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("应有 1 笔退款，实际 %d", len(results))
	}
	if results[0].UserID != f.memberA.ID {
		t.Errorf("退款对象应为成员A，实际 user_id=%d", results[0].UserID)
	}
	if got := results[0].Amount.StringFixed(2); got != "38.00" {
		t.Errorf("退款金额应为 38.00，实际 %s", got)
	}

	wallet, _ = f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if !wallet.Balance.Equal(balanceBeforeRefund.Add(results[0].Amount)) {
		t.Errorf("退款后余额应恢复：退款前 %s + 退款 %s，实际余额 %s",
			balanceBeforeRefund, results[0].Amount, wallet.Balance)
	}

	fresh, _ := f.db.GetDiningTable(tbl.ID)
	if fresh.Status != model.TableCancelled {
		t.Errorf("退款后餐桌状态应为 cancelled，实际 %s", fresh.Status)
	}

	bills, _ := f.db.ListBillsByTable(tbl.ID)
	if len(bills) != 1 || bills[0].Status != model.BillWaived {
		t.Errorf("账单状态应为 waived，实际 %+v", bills)
	}
}

// 只有已结算（settled）的桌能退款——事故里那种从未结算过的桌子该走别的路，
// 不该被 /refund 误用来"退一笔从未扣过的款"
func TestRefundTableRejectsNonSettledTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5)

	if _, err := f.svc.RefundTable(tbl.ID, f.leader.ID); err == nil {
		t.Error("进行中（open）的餐桌不应可退款")
	}
}

// 重复退款不应重复加钱：第二次调用时桌子已是 cancelled，状态守卫直接拒绝
func TestRefundTableTwiceIsRejected(t *testing.T) {
	f := setupFixture(t)
	tbl := settleOne(t, f, 1)

	if _, err := f.svc.RefundTable(tbl.ID, f.leader.ID); err != nil {
		t.Fatalf("首次退款应成功: %v", err)
	}
	wallet, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	balanceAfterFirst := wallet.Balance

	if _, err := f.svc.RefundTable(tbl.ID, f.leader.ID); err == nil {
		t.Error("重复退款应被拒绝（餐桌已是 cancelled）")
	}
	wallet, _ = f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if !wallet.Balance.Equal(balanceAfterFirst) {
		t.Errorf("重复退款不应改变余额：首次后 %s，二次后 %s", balanceAfterFirst, wallet.Balance)
	}
}

// 多人拼单的桌子退款时，每个人都按自己的账单金额拿回，不会串账
func TestRefundTableHandlesMultiplePersons(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil { // 76
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[1].ID, 3); err != nil { // 9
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

	results, err := f.svc.RefundTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("退款失败: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("应有 2 笔退款，实际 %d", len(results))
	}

	amounts := map[int64]string{}
	for _, r := range results {
		amounts[r.UserID] = r.Amount.StringFixed(2)
	}
	if amounts[f.memberA.ID] != "76.00" {
		t.Errorf("成员A 应退 76.00，实际 %s", amounts[f.memberA.ID])
	}
	if amounts[f.memberB.ID] != "9.00" {
		t.Errorf("成员B 应退 9.00，实际 %s", amounts[f.memberB.ID])
	}
}
