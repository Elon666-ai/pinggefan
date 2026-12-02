package repo

import (
	"os"
	"testing"
	"time"

	"orderDishBot/internal/model"
)

func TestPaymentAccountCRUD(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	db, err := Open(dsn)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer db.Close()

	leader, err := db.GetOrCreateUser(time.Now().UnixNano()%1_000_000_000, "收款测试团主")
	if err != nil {
		t.Fatal(err)
	}

	// 新增
	a := &model.PaymentAccount{
		LeaderUserID: leader.ID, Method: model.PayGcash,
		Account: "09171234567", AccountName: "张三",
	}
	if err := db.UpsertPaymentAccount(a); err != nil {
		t.Fatalf("新增失败: %v", err)
	}
	got, err := db.GetPaymentAccount(leader.ID, model.PayGcash)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if got.Account != "09171234567" || got.AccountName != "张三" {
		t.Errorf("数据不符: %+v", got)
	}

	// 同方式再次写入应为更新而非新增
	a.Account = "09180000000"
	if err := db.UpsertPaymentAccount(a); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	list, err := db.ListPaymentAccounts(leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("同一方式应只有 1 条，实际 %d", len(list))
	}
	if list[0].Account != "09180000000" {
		t.Errorf("应已更新为新账号，实际 %s", list[0].Account)
	}

	// 多方式并存
	if err := db.UpsertPaymentAccount(&model.PaymentAccount{
		LeaderUserID: leader.ID, Method: model.PayCash, Account: "面交团主",
	}); err != nil {
		t.Fatal(err)
	}
	list, _ = db.ListPaymentAccounts(leader.ID)
	if len(list) != 2 {
		t.Errorf("应有 2 种方式，实际 %d", len(list))
	}

	// 收款码可单独保存，且账号文字可留空
	if err := db.UpsertPaymentAccount(&model.PaymentAccount{
		LeaderUserID: leader.ID, Method: model.PayGcash, QRPath: "qr_test.png",
	}); err != nil {
		t.Fatalf("仅收款码应可保存: %v", err)
	}
	got, err = db.GetPaymentAccount(leader.ID, model.PayGcash)
	if err != nil {
		t.Fatal(err)
	}
	if got.QRPath != "qr_test.png" {
		t.Errorf("收款码路径应保存，实际 %q", got.QRPath)
	}
	if got.Account != "" {
		t.Errorf("账号文字应为空，实际 %q", got.Account)
	}

	// 删除后不再返回
	if err := db.DeletePaymentAccount(leader.ID, model.PayGcash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetPaymentAccount(leader.ID, model.PayGcash); err == nil {
		t.Error("删除后不应还能读到")
	}
	list, _ = db.ListPaymentAccounts(leader.ID)
	if len(list) != 1 {
		t.Errorf("删除后应剩 1 种，实际 %d", len(list))
	}
}
