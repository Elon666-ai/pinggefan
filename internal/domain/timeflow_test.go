package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// 只要余额为负（已欠费）就不可参与团餐；充值恢复后可点。
func TestPlaceOrderRejectsAnyOverdraft(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	wallet, err := f.db.GetOrCreateWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.db.ApplyWalletChange(wallet.ID, model.TxConsume,
		decimal.RequireFromString("-1.00"), model.RefManual, nil, f.leader.ID, "测试欠费"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PlaceOrder(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err == nil {
		t.Error("欠费 1 元也应拒绝点餐")
	}
	if _, _, err := f.db.ApplyWalletChange(wallet.ID, model.TxTopup,
		decimal.RequireFromString("10.00"), model.RefManual, nil, f.leader.ID, "充值"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.PlaceOrder(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Errorf("充值后应可点餐: %v", err)
	}
}

// 补餐已下线：发单后推进直接进入「出餐时间」，不可补餐，可结算。
func TestAdvanceOrderSentToServing(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	f.sendOrder(t, tbl)

	if err := f.db.AdvanceSupplementStatuses(time.Now()); err != nil {
		t.Fatal(err)
	}
	fresh, _ := f.db.GetDiningTable(tbl.ID)
	if fresh.Status != model.TableServing {
		t.Fatalf("发单后推进应直接进入出餐时间，实际 %s", fresh.Status)
	}

	// 不可补餐
	if _, err := f.svc.PlaceSupplementOrder(tbl.ID, f.memberB.ID, f.dishes[1].ID, 1); err == nil {
		t.Error("出餐时间不应接受补餐")
	}

	// 可结算
	if _, err := f.svc.PayAndSettle(tbl.ID); err != nil {
		t.Fatalf("出餐时间应可结算: %v", err)
	}
}

// 截止后推进进入「出餐时间」：不可补餐，且此时才能结算。
func TestAdvanceToServingThenAllowPaid(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	f.sendOrder(t, tbl)

	// 把补餐截止改到过去，再推进 => 出餐时间
	if err := f.db.MarkOrderSent(tbl.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.db.AdvanceSupplementStatuses(time.Now()); err != nil {
		t.Fatal(err)
	}
	fresh, _ := f.db.GetDiningTable(tbl.ID)
	if fresh.Status != model.TableServing {
		t.Fatalf("补餐已截止应进入出餐时间，实际 %s", fresh.Status)
	}

	// 出餐时间不可补餐
	if _, err := f.svc.PlaceSupplementOrder(tbl.ID, f.memberB.ID, f.dishes[1].ID, 1); err == nil {
		t.Error("出餐时间不应接受补餐")
	}

	// 出餐时间可结算
	if _, err := f.svc.PayAndSettle(tbl.ID); err != nil {
		t.Fatalf("出餐时间应可结算: %v", err)
	}
}
