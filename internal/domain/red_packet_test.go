package domain

import (
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func TestSendRedPacketCreditsMember(t *testing.T) {
	f := setupFixture(t)
	externalChat(t, f, true) // memberA joins one of the leader's groups

	res, err := f.svc.SendRedPacket(f.leader.ID, f.memberA.ID,
		decimal.RequireFromString("25.00"), "部分退款")
	if err != nil {
		t.Fatalf("发红包失败: %v", err)
	}
	if !res.NewBalance.Equal(decimal.RequireFromString("25.00")) {
		t.Errorf("新余额 = %s, want 25.00", res.NewBalance)
	}
	wallet, err := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	txs, err := f.db.ListTransactionsByWallet(wallet.ID, 10)
	if err != nil || len(txs) == 0 {
		t.Fatalf("查询流水失败: %v", err)
	}
	if txs[0].Type != model.TxRefund {
		t.Errorf("红包流水类型 = %s, want refund", txs[0].Type)
	}
	if txs[0].Note != "红包：部分退款" {
		t.Errorf("红包备注 = %q", txs[0].Note)
	}
}

func TestSendRedPacketRejectsNonMember(t *testing.T) {
	f := setupFixture(t)
	_, err := f.svc.SendRedPacket(f.leader.ID, f.memberB.ID,
		decimal.RequireFromString("10.00"), "")
	if err == nil {
		t.Fatal("非团员不应收到红包")
	}
}
