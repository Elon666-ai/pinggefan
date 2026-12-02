package domain

import (
	"testing"

	"orderDishBot/internal/model"
)

// 核心场景：店主没送餐，桌子早已 order_sent（已下单未结算），团主要能直接
// 取消而不必先绕道 /reopen。此时可能有未扣款应收账单，但钱没动，取消只需清掉
// 这些应收，不涉及退款。
func TestCancelTableFromOrderSent(t *testing.T) {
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

	res, err := f.svc.CancelTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	if res.Refunded {
		t.Error("order_sent 状态下取消不应触发退款（还没有账单）")
	}
	if res.Table.Status != model.TableCancelled {
		t.Errorf("状态应为 cancelled，实际 %s", res.Table.Status)
	}
}

// 进行中（open）的桌子同样可以取消，跟原有 /canceltable 行为一致
func TestCancelTableFromOpen(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5)

	res, err := f.svc.CancelTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	if res.Table.Status != model.TableCancelled {
		t.Errorf("状态应为 cancelled，实际 %s", res.Table.Status)
	}
}

// 已成团但未代付（succeeded）同样可直接取消，不需要账单处理
func TestCancelTableFromSucceeded(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	res, err := f.svc.CancelTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	if res.Refunded {
		t.Error("succeeded 状态下取消不应触发退款")
	}
	if res.Table.Status != model.TableCancelled {
		t.Errorf("状态应为 cancelled，实际 %s", res.Table.Status)
	}
}

// 已结算（settled）的桌子取消时必须先退款——这是本命令跟 /refund 共享的路径，
// 钱要真的回到会员钱包，而不只是把状态改掉。
func TestCancelTableFromSettledRefunds(t *testing.T) {
	f := setupFixture(t)
	tbl := settleOne(t, f, 1) // 1 份红烧肉 = 38

	walletBefore, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)

	res, err := f.svc.CancelTable(tbl.ID, f.leader.ID)
	if err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	if !res.Refunded {
		t.Error("settled 状态下取消应触发退款")
	}
	if len(res.Refunds) != 1 {
		t.Fatalf("应有 1 笔退款，实际 %d", len(res.Refunds))
	}
	if got := res.Refunds[0].Amount.StringFixed(2); got != "38.00" {
		t.Errorf("退款金额应为 38.00，实际 %s", got)
	}
	if res.Table.Status != model.TableCancelled {
		t.Errorf("状态应为 cancelled，实际 %s", res.Table.Status)
	}

	walletAfter, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if !walletAfter.Balance.Equal(walletBefore.Balance.Add(res.Refunds[0].Amount)) {
		t.Errorf("钱包余额应恢复：取消前 %s + 退款 %s，实际余额 %s",
			walletBefore.Balance, res.Refunds[0].Amount, walletAfter.Balance)
	}
}

// 已取消的桌子不能重复取消
func TestCancelTableRejectsAlreadyCancelled(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5)

	if _, err := f.svc.CancelTable(tbl.ID, f.leader.ID); err != nil {
		t.Fatalf("首次取消失败: %v", err)
	}
	if _, err := f.svc.CancelTable(tbl.ID, f.leader.ID); err == nil {
		t.Error("已取消的餐桌不应可重复取消")
	}
}

// 重复取消 settled 状态的桌子不应重复退款
func TestCancelTableFromSettledTwiceDoesNotDoubleRefund(t *testing.T) {
	f := setupFixture(t)
	tbl := settleOne(t, f, 1)

	if _, err := f.svc.CancelTable(tbl.ID, f.leader.ID); err != nil {
		t.Fatalf("首次取消失败: %v", err)
	}
	walletAfterFirst, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)

	if _, err := f.svc.CancelTable(tbl.ID, f.leader.ID); err == nil {
		t.Error("已取消（现为 cancelled）的餐桌不应可重复取消")
	}
	walletAfterSecond, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if !walletAfterSecond.Balance.Equal(walletAfterFirst.Balance) {
		t.Errorf("重复取消不应重复退款：首次后 %s，二次尝试后 %s",
			walletAfterFirst.Balance, walletAfterSecond.Balance)
	}
}

// 取消不存在的桌子应报错，不应 panic
func TestCancelTableRejectsNonexistentTable(t *testing.T) {
	f := setupFixture(t)
	if _, err := f.svc.CancelTable(999999999, f.leader.ID); err == nil {
		t.Error("不存在的餐桌应报错")
	}
}
