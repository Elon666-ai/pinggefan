package repo

import (
	"os"
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// TestSchemaAndWalletFlow exercises the real MySQL schema end to end.
// It is skipped unless TEST_MYSQL_DSN is set, e.g.
//
//	set TEST_MYSQL_DSN=root:pass@tcp(127.0.0.1:3306)/pingefan_test?charset=utf8mb4&parseTime=true&loc=Local
//	go test ./internal/repo/...
//
// The target database must exist and is left populated after the run.
func TestSchemaAndWalletFlow(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}

	db, err := Open(dsn)
	if err != nil {
		t.Fatalf("打开数据库（含建表迁移）失败: %v", err)
	}
	defer db.Close()

	leader, err := db.GetOrCreateUser(900001, "团主甲")
	if err != nil {
		t.Fatalf("创建团主失败: %v", err)
	}
	member, err := db.GetOrCreateUser(900002, "成员乙")
	if err != nil {
		t.Fatalf("创建成员失败: %v", err)
	}

	if err := db.GrantRole(leader.ID, model.RoleLeader); err != nil {
		t.Fatalf("授予团主角色失败: %v", err)
	}
	ok, err := db.HasRole(leader.ID, model.RoleLeader)
	if err != nil || !ok {
		t.Fatalf("角色校验失败: ok=%v err=%v", ok, err)
	}

	w, err := db.GetOrCreateWallet(leader.ID, member.ID)
	if err != nil {
		t.Fatalf("创建钱包失败: %v", err)
	}
	start := w.Balance

	// 充值 100
	after, _, err := db.ApplyWalletChange(w.ID, model.TxTopup, decimal.RequireFromString("100.00"),
		model.RefManual, nil, leader.ID, "测试充值")
	if err != nil {
		t.Fatalf("充值失败: %v", err)
	}
	if want := start.Add(decimal.RequireFromString("100.00")); !after.Equal(want) {
		t.Errorf("充值后余额应为 %s，实际 %s", want, after)
	}

	// 消费 150，验证允许透支（余额可为负）
	after2, _, err := db.ApplyWalletChange(w.ID, model.TxConsume, decimal.RequireFromString("-150.00"),
		model.RefManual, nil, leader.ID, "测试消费")
	if err != nil {
		t.Fatalf("消费失败: %v", err)
	}
	if want := after.Sub(decimal.RequireFromString("150.00")); !after2.Equal(want) {
		t.Errorf("消费后余额应为 %s，实际 %s", want, after2)
	}

	// 流水应完整记录
	txs, err := db.ListTransactionsByWallet(w.ID, 10)
	if err != nil {
		t.Fatalf("查询流水失败: %v", err)
	}
	if len(txs) < 2 {
		t.Errorf("应至少有 2 条流水，实际 %d", len(txs))
	}
	for _, tx := range txs {
		if !tx.BalanceBefore.Add(tx.Amount).Equal(tx.BalanceAfter) {
			t.Errorf("流水 #%d 前后余额不自洽: %s + %s != %s",
				tx.ID, tx.BalanceBefore, tx.Amount, tx.BalanceAfter)
		}
	}
}
