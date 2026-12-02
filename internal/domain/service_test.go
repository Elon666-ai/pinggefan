package domain

import (
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// newTestService connects to the MySQL instance named by TEST_MYSQL_DSN.
// Skipped when the variable is unset so ordinary `go test ./...` stays offline.
func newTestService(t *testing.T) (*Service, *repo.DB) {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewService(db), db
}

// uniq derives collision-free telegram ids per test run.
func uniq() int64 { return time.Now().UnixNano() % 1_000_000_000 }

type fixture struct {
	svc        *Service
	db         *repo.DB
	leader     *model.User
	memberA    *model.User
	memberB    *model.User
	restaurant *model.Restaurant
	dishes     []model.MenuItem
}

// setupFixture builds a leader, two members, a claimed restaurant and a 2-item menu.
func setupFixture(t *testing.T) *fixture {
	t.Helper()
	svc, db := newTestService(t)
	base := uniq()

	leader, err := db.GetOrCreateUser(base+1, "团主")
	if err != nil {
		t.Fatalf("创建团主失败: %v", err)
	}
	memberA, err := db.GetOrCreateUser(base+2, "成员A")
	if err != nil {
		t.Fatalf("创建成员A失败: %v", err)
	}
	memberB, err := db.GetOrCreateUser(base+3, "成员B")
	if err != nil {
		t.Fatalf("创建成员B失败: %v", err)
	}
	owner, err := db.GetOrCreateUser(base+4, "店主")
	if err != nil {
		t.Fatalf("创建店主失败: %v", err)
	}

	if err := db.GrantRole(leader.ID, model.RoleLeader); err != nil {
		t.Fatalf("授予团主角色失败: %v", err)
	}

	rid, err := db.CreateRestaurant("测试餐馆", leader.ID)
	if err != nil {
		t.Fatalf("创建餐馆失败: %v", err)
	}
	if err := db.ClaimRestaurant(rid, owner.ID); err != nil {
		t.Fatalf("认领餐馆失败: %v", err)
	}
	restaurant, err := db.GetRestaurant(rid)
	if err != nil {
		t.Fatalf("查询餐馆失败: %v", err)
	}

	if _, err := db.AddMenuItem(rid, "红烧肉", decimal.RequireFromString("38.00"), "份"); err != nil {
		t.Fatalf("添加菜品失败: %v", err)
	}
	if _, err := db.AddMenuItem(rid, "米饭", decimal.RequireFromString("3.00"), "碗"); err != nil {
		t.Fatalf("添加菜品失败: %v", err)
	}
	dishes, err := db.ListMenuItems(rid)
	if err != nil || len(dishes) < 2 {
		t.Fatalf("查询菜单失败: %v (共 %d 项)", err, len(dishes))
	}

	return &fixture{svc: svc, db: db, leader: leader, memberA: memberA,
		memberB: memberB, restaurant: restaurant, dishes: dishes}
}

func (f *fixture) openTable(t *testing.T, minQty int64) *model.DiningTable {
	t.Helper()
	chat, err := f.db.GetOrCreateChat(-uniq(), "测试群")
	if err != nil {
		t.Fatalf("创建群失败: %v", err)
	}
	tbl := &model.DiningTable{
		Name:            TableName(time.Now(), f.leader.DisplayName),
		ChatID:          chat.ID,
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

// markServing forces a table into 出餐时间 so the settle paths can run. In
// production the supplement ticker promotes supplement -> serving at the cutoff.
func (f *fixture) markServing(t *testing.T, tableID int64) {
	t.Helper()
	if err := f.db.SetTableStatus(tableID, model.TableServing, ""); err != nil {
		t.Fatalf("切换到出餐时间失败: %v", err)
	}
}

// 主动结算（CloseTableManually）无视门槛：只要有人点单就成团下单，对应团主
// 主动 /closetable 的语义。到点自动判定（EvaluateTable）才按门槛决定流团。
func TestCloseTableManuallySucceedsBelowThreshold(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 5) // 门槛 5 份，却只点 1 份
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}

	res, err := f.svc.CloseTableManually(tbl)
	if err != nil {
		t.Fatalf("主动结算失败: %v", err)
	}
	if !res.Succeeded {
		t.Fatal("主动结算应成团，即使 1 份未达门槛 5 份")
	}
	if res.TotalQty != 1 {
		t.Errorf("总份数应为 1，实际 %d", res.TotalQty)
	}
	if res.OrderText == "" {
		t.Error("成团后应生成给餐馆的订单文本")
	}
	fresh, err := f.db.GetDiningTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.TableSucceeded {
		t.Errorf("主动结算后状态应为 succeeded，实际 %s", fresh.Status)
	}
}

// 主动结算但整桌无人点单：拒绝并保持 open，避免给店家发一张空订单。
func TestCloseTableManuallyRejectsEmptyTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.svc.CloseTableManually(tbl); err == nil {
		t.Fatal("无人点单时主动结算应报错")
	}
	fresh, err := f.db.GetDiningTable(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Status != model.TableOpen {
		t.Errorf("被拒绝的结算不应改变状态，应仍为 open，实际 %s", fresh.Status)
	}
}

// TestGroupBuySucceedsAndSettles covers the happy path: enough dishes ordered,
// order recorded for the restaurant, bills deducted from wallets.
func TestGroupBuySucceedsAndSettles(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 3) // 门槛 3 份

	// A 点 2 份红烧肉 + 1 碗米饭；B 点 1 份红烧肉 => 共 4 份，达标
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatalf("下单失败: %v", err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[1].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberB.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}

	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if !res.Succeeded {
		t.Fatalf("4 份应达到门槛 3 份，却判定为流团")
	}
	if res.TotalQty != 4 {
		t.Errorf("总份数应为 4，实际 %d", res.TotalQty)
	}
	// 2*38 + 1*3 + 1*38 = 117
	if got := res.GrandTotal.StringFixed(2); got != "117.00" {
		t.Errorf("总额应为 117.00，实际 %s", got)
	}
	if res.OrderText == "" {
		t.Error("成团后应生成给餐馆的订单文本")
	}

	// 订单应已落库
	orders, err := f.db.ListOrdersByRestaurant(f.restaurant.ID, 10)
	if err != nil || len(orders) == 0 {
		t.Fatalf("餐馆订单未落库: %v (共 %d 条)", err, len(orders))
	}

	// 推送订单 -> 团主代付 -> 结算扣款
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatalf("标记已下单失败: %v", err)
	}
	tbl, _ = f.db.GetDiningTable(tbl.ID)

	bills, err := f.svc.SettleTable(tbl)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if len(bills) != 2 {
		t.Fatalf("应生成 2 人账单，实际 %d", len(bills))
	}

	for _, b := range bills {
		switch b.UserID {
		case f.memberA.ID:
			if got := b.Amount.StringFixed(2); got != "79.00" {
				t.Errorf("成员A 应付 79.00，实际 %s", got)
			}
		case f.memberB.ID:
			if got := b.Amount.StringFixed(2); got != "38.00" {
				t.Errorf("成员B 应付 38.00，实际 %s", got)
			}
		}
		// 未充值即消费，余额应为负（允许透支）
		if !b.Overdrawn {
			t.Errorf("%s 未充值就消费，余额应为负，实际 %s", b.DisplayName, b.NewBalance)
		}
	}

	// 餐桌应转为已结算
	tbl, _ = f.db.GetDiningTable(tbl.ID)
	if tbl.Status != model.TableSettled {
		t.Errorf("餐桌状态应为 settled，实际 %s", tbl.Status)
	}
}

// TestGroupBuyFailsBelowThreshold verifies a table that misses the minimum is
// marked failed, produces no order and no bills, but keeps the order lines.
func TestGroupBuyFailsBelowThreshold(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10) // 门槛 10 份，故意不达标

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatalf("下单失败: %v", err)
	}

	res, err := f.svc.EvaluateTable(tbl)
	if err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if res.Succeeded {
		t.Fatal("2 份未达门槛 10 份，应判定为流团")
	}
	if res.OrderText != "" {
		t.Error("流团不应生成订单文本")
	}

	tbl, _ = f.db.GetDiningTable(tbl.ID)
	if tbl.Status != model.TableFailed {
		t.Errorf("餐桌状态应为 failed，实际 %s", tbl.Status)
	}

	// 点单记录须保留
	items, err := f.db.ListTableItems(tbl.ID)
	if err != nil || len(items) == 0 {
		t.Errorf("流团后点单记录应保留，实际 %d 条 (err=%v)", len(items), err)
	}

	// 不应产生账单
	bills, err := f.db.ListBillsByTable(tbl.ID)
	if err != nil {
		t.Fatalf("查询账单失败: %v", err)
	}
	if len(bills) != 0 {
		t.Errorf("流团不应生成账单，实际 %d 条", len(bills))
	}
}

// TestTopupThenSettleKeepsBalancePositive walks the top-up path and checks the
// wallet covers the meal afterwards.
func TestTopupThenSettleKeepsBalancePositive(t *testing.T) {
	f := setupFixture(t)

	wallet, err := f.db.GetOrCreateWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatalf("创建钱包失败: %v", err)
	}
	topupID, err := f.db.CreateTopupRequest(wallet.ID, model.PayGcash,
		decimal.RequireFromString("200.00"), "file_123", "测试充值", f.memberA.ID)
	if err != nil {
		t.Fatalf("提交充值失败: %v", err)
	}

	// 待确认列表应能查到
	pending, err := f.db.ListPendingTopupsByLeader(f.leader.ID)
	if err != nil {
		t.Fatalf("查询待确认充值失败: %v", err)
	}
	found := false
	for _, p := range pending {
		if p.ID == topupID {
			found = true
		}
	}
	if !found {
		t.Fatal("新提交的充值应出现在团主待确认列表中")
	}

	_, balance, err := f.svc.ConfirmTopup(topupID, f.leader.ID)
	if err != nil {
		t.Fatalf("确认充值失败: %v", err)
	}
	if got := balance.StringFixed(2); got != "200.00" {
		t.Errorf("充值后余额应为 200.00，实际 %s", got)
	}

	// 重复确认应被拒绝
	if _, _, err := f.svc.ConfirmTopup(topupID, f.leader.ID); err == nil {
		t.Error("重复确认同一笔充值应报错")
	}

	// 点 1 份红烧肉(38)，结算后余额应为 162
	tbl := f.openTable(t, 1)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatalf("标记已下单失败: %v", err)
	}
	f.markServing(t, tbl.ID)
	tbl, _ = f.db.GetDiningTable(tbl.ID)

	bills, err := f.svc.SettleTable(tbl)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if len(bills) != 1 {
		t.Fatalf("应有 1 份账单，实际 %d", len(bills))
	}
	if got := bills[0].NewBalance.StringFixed(2); got != "162.00" {
		t.Errorf("结算后余额应为 162.00，实际 %s", got)
	}
	if bills[0].Overdrawn {
		t.Error("余额充足时不应标记为透支")
	}
}

// TestSettleTwiceDoesNotDoubleCharge guards the money path against repeated
// /paid commands.
func TestSettleTwiceDoesNotDoubleCharge(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatalf("拼饭判定失败: %v", err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatalf("标记已下单失败: %v", err)
	}
	f.markServing(t, tbl.ID)
	tbl, _ = f.db.GetDiningTable(tbl.ID)

	if _, err := f.svc.SettleTable(tbl); err != nil {
		t.Fatalf("首次结算失败: %v", err)
	}
	wallet, _ := f.db.GetWallet(f.leader.ID, f.memberA.ID)
	balanceAfterFirst := wallet.Balance

	// 再次结算：账单已 paid，不应重复扣款
	tbl.Status = model.TableServing // 绕过状态检查，模拟重复调用
	if _, err := f.svc.SettleTable(tbl); err != nil {
		t.Fatalf("二次结算不应报错: %v", err)
	}
	wallet, _ = f.db.GetWallet(f.leader.ID, f.memberA.ID)

	if !wallet.Balance.Equal(balanceAfterFirst) {
		t.Errorf("重复结算不应重复扣款：首次后 %s，二次后 %s",
			balanceAfterFirst, wallet.Balance)
	}
}

// TestEvaluateRejectsNonOpenTable ensures a table can only be judged once.
func TestEvaluateRejectsNonOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("下单失败: %v", err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatalf("首次判定失败: %v", err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err == nil {
		t.Error("已判定过的餐桌再次判定应报错")
	}
}
