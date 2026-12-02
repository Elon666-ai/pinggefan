package repo

import (
	"os"
	"testing"
	"time"

	"orderDishBot/internal/model"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	db, err := Open(dsn)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func uniqN() int64 { return time.Now().UnixNano() % 1_000_000_000 }

func TestBindChatLeaderOnlyOnce(t *testing.T) {
	db := openTestDB(t)
	base := uniqN()

	a, err := db.GetOrCreateUser(base, "团主A")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.GetOrCreateUser(base+1, "团主B")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := db.GetOrCreateChat(-base, "测试群")
	if err != nil {
		t.Fatal(err)
	}

	// 首次绑定成功
	ok, err := db.BindChatLeader(chat.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("首个团主应绑定成功")
	}

	// 第二个团主抢不到
	ok, err = db.BindChatLeader(chat.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("群已有团主时不应再次绑定")
	}

	got, err := db.GetChatByID(chat.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LeaderUserID != a.ID {
		t.Errorf("团主应为 A(%d)，实际 %d", a.ID, got.LeaderUserID)
	}
	if got.LeaderBoundAt == nil {
		t.Error("应记录绑定时间")
	}
}

func TestTransferAndUnbindChatLeader(t *testing.T) {
	db := openTestDB(t)
	base := uniqN()

	a, _ := db.GetOrCreateUser(base, "团主A")
	b, _ := db.GetOrCreateUser(base+1, "团主B")
	chat, err := db.GetOrCreateChat(-base, "转让测试群")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.BindChatLeader(chat.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	// 转让给 B
	if err := db.TransferChatLeader(chat.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetChatByID(chat.ID)
	if got.LeaderUserID != b.ID {
		t.Errorf("转让后应为 B(%d)，实际 %d", b.ID, got.LeaderUserID)
	}

	// 释放后可被重新绑定
	if err := db.UnbindChatLeader(chat.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetChatByID(chat.ID)
	if got.LeaderUserID != 0 {
		t.Errorf("释放后应无团主，实际 %d", got.LeaderUserID)
	}
	ok, err := db.BindChatLeader(chat.ID, a.ID)
	if err != nil || !ok {
		t.Errorf("释放后应可重新绑定: ok=%v err=%v", ok, err)
	}
}

func TestListChatsByLeader(t *testing.T) {
	db := openTestDB(t)
	base := uniqN()

	leader, _ := db.GetOrCreateUser(base, "多群团主")
	c1, err := db.GetOrCreateChat(-base, "群1")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := db.GetOrCreateChat(-base-1, "群2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindChatLeader(c1.ID, leader.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindChatLeader(c2.ID, leader.ID); err != nil {
		t.Fatal(err)
	}

	// 一位团主可管理多个群，限制是「一个群一位团主」而非反向
	list, err := db.ListChatsByLeader(leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("应返回 2 个群，实际 %d", len(list))
	}
}

// 平台团（无 TG 群）可连续创建：invite_code 为空时必须存 NULL，否则
// UNIQUE(invite_code) 会让第二个团因空串重复而创建失败。
func TestCreatePlatformChatTwice(t *testing.T) {
	db := openTestDB(t)
	base := uniqN()

	leader, err := db.GetOrCreateUser(base, "平台团主")
	if err != nil {
		t.Fatal(err)
	}
	c1, err := db.CreatePlatformChat("平台团1", leader.ID, leader.ID, "")
	if err != nil {
		t.Fatalf("第一个平台团创建失败: %v", err)
	}
	c2, err := db.CreatePlatformChat("平台团2", leader.ID, leader.ID, "")
	if err != nil {
		t.Fatalf("第二个平台团创建失败: %v", err)
	}
	if c1.ID == c2.ID {
		t.Error("应创建两个不同的团")
	}
}

var _ = model.Chat{}
