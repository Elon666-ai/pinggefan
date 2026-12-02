package bot

import (
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// newTestBot connects to TEST_MYSQL_DSN, mirroring internal/domain's
// integration test setup. Skipped when unset so `go test ./...` stays offline.
func newTestBot(t *testing.T) *Bot {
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
	return &Bot{DB: db}
}

func uniqID() int64 { return time.Now().UnixNano() % 1_000_000_000 }

// makeTableInChat inserts a minimal dining table for resolvePayableTable
// lookups. leader_user_id and restaurant_id are foreign keys, so real rows
// are created first; no wallets or menu items are needed for this test.
func makeTableInChat(t *testing.T, b *Bot, chatID int64) *model.DiningTable {
	t.Helper()
	leader, err := b.DB.GetOrCreateUser(uniqID(), "测试团主")
	if err != nil {
		t.Fatalf("创建团主失败: %v", err)
	}
	restaurantID, err := b.DB.CreateRestaurant("测试餐馆", leader.ID)
	if err != nil {
		t.Fatalf("创建餐馆失败: %v", err)
	}
	tbl := &model.DiningTable{
		Name:         "测试桌",
		ChatID:       chatID,
		LeaderUserID: leader.ID,
		RestaurantID: restaurantID,
		Deadline:     time.Now().Add(time.Hour),
		MinQuantity:  1,
	}
	id, err := b.DB.CreateDiningTable(tbl)
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	got, err := b.DB.GetDiningTable(id)
	if err != nil {
		t.Fatalf("查询餐桌失败: %v", err)
	}
	return got
}

// /paid 桌号 必须拒绝跨群操作：群B 的团主不能拿群A 的桌号来结算，
// 否则一个团主可以随意结算别的群的账。
func TestResolvePayableTableRejectsCrossChatID(t *testing.T) {
	b := newTestBot(t)
	chatA, err := b.DB.GetOrCreateChat(-uniqID(), "群A")
	if err != nil {
		t.Fatal(err)
	}
	chatB, err := b.DB.GetOrCreateChat(-uniqID(), "群B")
	if err != nil {
		t.Fatal(err)
	}
	tblInA := makeTableInChat(t, b, chatA.ID)

	c := ctxWith("/paid " + decimal.NewFromInt(tblInA.ID).String())
	_, err = b.resolvePayableTable(c, chatB.ID)
	if err == nil {
		t.Fatal("群B 用群A 的桌号执行 /paid 应被拒绝")
	}
}

// 显式指定本群自己的桌号应该正常解析出该桌，不受状态影响（状态校验交给
// PayAndSettle 处理，resolvePayableTable 只负责定位与归属）。
func TestResolvePayableTableAcceptsOwnChatID(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "测试群")
	if err != nil {
		t.Fatal(err)
	}
	tbl := makeTableInChat(t, b, chat.ID)

	c := ctxWith("/paid " + decimal.NewFromInt(tbl.ID).String())
	got, err := b.resolvePayableTable(c, chat.ID)
	if err != nil {
		t.Fatalf("本群桌号应能正常解析: %v", err)
	}
	if got.ID != tbl.ID {
		t.Errorf("应返回桌 #%d，实际 #%d", tbl.ID, got.ID)
	}
}

// 非数字的参数应给出清晰错误，而不是被当成 0 或触发别的歧义行为
func TestResolvePayableTableRejectsNonNumericArg(t *testing.T) {
	b := newTestBot(t)
	c := ctxWith("/paid abc")
	if _, err := b.resolvePayableTable(c, 1); err == nil {
		t.Error("非数字桌号应报错")
	}
}

// 桌号现在是必选参数：不带桌号的 /paid 不再回退到"本群唯一待代付的桌"，
// 而应直接给出用法提示。空参数在触库前就返回，故无需 TEST_MYSQL_DSN。
func TestResolvePayableTableRequiresArg(t *testing.T) {
	b := &Bot{}
	c := ctxWith("/paid")
	if _, err := b.resolvePayableTable(c, 1); err == nil {
		t.Error("不带桌号的 /paid 应报错要求桌号")
	}
}
