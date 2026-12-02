package bot

import (
	"strconv"
	"testing"
)

// /canceltable 桌号 必须拒绝跨群操作：群B 的团主不能拿群A 的桌号取消，
// 否则一个团主可以任意取消别的群的桌（甚至触发退款）。
func TestResolveGroupTableRejectsCrossChatID(t *testing.T) {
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

	if _, err := b.resolveGroupTable(strconv.FormatInt(tblInA.ID, 10), chatB.ID); err == nil {
		t.Fatal("群B 用群A 的桌号执行 /canceltable 应被拒绝")
	}
}

// 本群自己的桌号应正常解析，不受桌子当前状态影响——状态校验交给
// Service.CancelTable，resolveGroupTable 只负责定位与归属。
func TestResolveGroupTableAcceptsOwnChatID(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "测试群")
	if err != nil {
		t.Fatal(err)
	}
	tbl := makeTableInChat(t, b, chat.ID)

	got, err := b.resolveGroupTable(strconv.FormatInt(tbl.ID, 10), chat.ID)
	if err != nil {
		t.Fatalf("本群桌号应能正常解析: %v", err)
	}
	if got.ID != tbl.ID {
		t.Errorf("应返回桌 #%d，实际 #%d", tbl.ID, got.ID)
	}
}

// 非数字参数应给出清晰错误
func TestResolveGroupTableRejectsNonNumericArg(t *testing.T) {
	b := newTestBot(t)
	if _, err := b.resolveGroupTable("abc", 1); err == nil {
		t.Error("非数字桌号应报错")
	}
}

// 不存在的桌号应报错而非 panic
func TestResolveGroupTableRejectsNonexistentID(t *testing.T) {
	b := newTestBot(t)
	if _, err := b.resolveGroupTable("999999999", 1); err == nil {
		t.Error("不存在的餐桌应报错")
	}
}
