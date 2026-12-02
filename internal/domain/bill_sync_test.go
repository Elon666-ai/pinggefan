package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// helper: 两人点单并成团发单（order_sent），返回餐桌。
// A：2 份红烧肉(38) + 1 碗米饭(3) = 79；B：1 份红烧肉 = 38。
func orderSentTwoPeople(t *testing.T, f *fixture) *model.DiningTable {
	t.Helper()
	tbl := f.openTable(t, 3)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[1].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.db.GetDiningTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func billAmount(t *testing.T, f *fixture, tableID, userID int64) (string, model.BillStatus) {
	t.Helper()
	bills, err := f.db.ListBillsByTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bills {
		if b.UserID == userID {
			return b.Amount.StringFixed(2), b.Status
		}
	}
	t.Fatalf("未找到 user %d 在餐桌 %d 的账单", userID, tableID)
	return "", ""
}

// 发单给店主（order_sent）时就按实时点单生成未扣款应收账单，且不动余额。
func TestOrderSentGeneratesUnpaidBills(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)

	bills, err := f.db.ListBillsByTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bills) != 2 {
		t.Fatalf("应收账单应有 2 条，实际 %d", len(bills))
	}
	for _, b := range bills {
		if b.Status != model.BillUnpaid {
			t.Errorf("发单时账单应为未扣款，实际 %s", b.Status)
		}
	}
	if amt, _ := billAmount(t, f, tbl.ID, f.memberA.ID); amt != "79.00" {
		t.Errorf("成员A 应收 79.00，实际 %s", amt)
	}
	if amt, _ := billAmount(t, f, tbl.ID, f.memberB.ID); amt != "38.00" {
		t.Errorf("成员B 应收 38.00，实际 %s", amt)
	}
}

// 换菜后应收账单金额随实时点单刷新。
func TestReorderRefreshesBill(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)

	// A 换成 3 份红烧肉(38)：79 -> 114
	if _, err := f.svc.ReorderTable(tbl.ID, f.memberA.ID, f.dishes[0].ID, 3); err != nil {
		t.Fatalf("换菜失败: %v", err)
	}

	if amt, status := billAmount(t, f, tbl.ID, f.memberA.ID); amt != "114.00" || status != model.BillUnpaid {
		t.Errorf("换菜后应收应为 114.00 且未扣款，实际 %s/%s", amt, status)
	}
	if amt, _ := billAmount(t, f, tbl.ID, f.memberB.ID); amt != "38.00" {
		t.Errorf("未换菜的成员B 应收应保持 38.00，实际 %s", amt)
	}
}

// 取消已下单的桌子：未扣款应收账单被清除，不留幽灵应收。
func TestCancelOrderSentClearsBills(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)

	if _, err := f.svc.CancelTable(tbl.ID, f.leader.ID); err != nil {
		t.Fatalf("取消失败: %v", err)
	}
	bills, err := f.db.ListBillsByTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bills) != 0 {
		t.Errorf("取消后不应留下应收账单，实际 %d 条", len(bills))
	}
}

// 重开已下单的桌子：旧的未扣款应收先清掉，重新发单时再按新点单重建。
func TestReopenOrderSentClearsBills(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)

	if _, err := f.svc.ReopenTable(tbl.ID, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatalf("重开失败: %v", err)
	}
	bills, err := f.db.ListBillsByTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bills) != 0 {
		t.Errorf("重开后应清除未扣款应收，实际 %d 条", len(bills))
	}
}

// 升级回填：老数据已下单但没有账单，启动回填后按实时点单补上。
func TestBackfillOrderSentBills(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)
	if err := f.db.DeleteUnpaidBillsByTable(tbl.ID); err != nil {
		t.Fatal(err)
	}

	if err := f.svc.BackfillOrderSentBills(); err != nil {
		t.Fatalf("回填失败: %v", err)
	}
	if amt, status := billAmount(t, f, tbl.ID, f.memberA.ID); amt != "79.00" || status != model.BillUnpaid {
		t.Errorf("回填后成员A 应为未扣款 79.00，实际 %s/%s", amt, status)
	}
}

// 代付结算仍然照常扣款：应收变已收，余额被扣（允许透支）。
func TestPayAndSettleStillDeducts(t *testing.T) {
	f := setupFixture(t)
	tbl := orderSentTwoPeople(t, f)

	f.markServing(t, tbl.ID)
	if _, err := f.svc.PayAndSettle(tbl.ID); err != nil {
		t.Fatalf("代付失败: %v", err)
	}
	if amt, status := billAmount(t, f, tbl.ID, f.memberA.ID); amt != "79.00" || status != model.BillPaid {
		t.Errorf("代付后账单应为已扣款 79.00，实际 %s/%s", amt, status)
	}

	wallet, err := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !wallet.Balance.Equal(decimal.RequireFromString("79").Neg()) {
		t.Errorf("成员A 余额应被扣为 -79.00，实际 %s", wallet.Balance)
	}
}
