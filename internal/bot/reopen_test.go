package bot

import (
	"strconv"
	"testing"
)

// 核心 bug 场景：群里先后开过两桌，桌 A 流团在先，团主随后又开了桌 B。
// 若 /reopen 不认桌号只认"本群最新一桌"，团主想重开 A 时会被错误地指向 B。
// 用桌号显式指定后必须精确命中 A，不能被"更新的桌子"抢走。
func TestResolveReopenTargetPicksExplicitTableOverLatest(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "多桌重开测试群")
	if err != nil {
		t.Fatal(err)
	}
	tblA := makeTableInChat(t, b, chat.ID) // 更早开的桌，团主想重开这桌
	tblB := makeTableInChat(t, b, chat.ID) // 之后新开的桌，是"本群最新一桌"

	fields := []string{strconv.FormatInt(tblA.ID, 10), "13:00"}
	got, timeFields, err := b.resolveReopenTarget(fields, chat.ID)
	if err != nil {
		t.Fatalf("显式桌号应能正常解析: %v", err)
	}
	if got.ID != tblA.ID {
		t.Errorf("应命中桌 #%d（显式指定），实际命中 #%d（可能误取了最新的 #%d）",
			tblA.ID, got.ID, tblB.ID)
	}
	if len(timeFields) != 1 || timeFields[0] != "13:00" {
		t.Errorf("剩余字段应只含时间参数，实际 %v", timeFields)
	}
}

// 不带桌号时保留原有习惯：操作本群最新一桌，不强制团主每次都输入桌号。
func TestResolveReopenTargetFallsBackToLatestWithoutID(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "单桌重开测试群")
	if err != nil {
		t.Fatal(err)
	}
	tbl := makeTableInChat(t, b, chat.ID)

	got, timeFields, err := b.resolveReopenTarget([]string{"13:00"}, chat.ID)
	if err != nil {
		t.Fatalf("无桌号时应回退到最新一桌: %v", err)
	}
	if got.ID != tbl.ID {
		t.Errorf("应返回桌 #%d，实际 #%d", tbl.ID, got.ID)
	}
	if len(timeFields) != 1 || timeFields[0] != "13:00" {
		t.Errorf("时间参数应原样保留，实际 %v", timeFields)
	}
}

// 只有一个参数时，即使它是纯数字也不能当桌号解析——否则 "/reopen 1300"
// 这种误输入的纯数字时间会被错当成桌号，报错信息会文不对题。
// 桌号只在"至少两个参数"时才生效，此时唯一参数仍应交给 parseDeadline 处理。
func TestResolveReopenTargetSingleNumericFieldIsNotTableID(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "单参数测试群")
	if err != nil {
		t.Fatal(err)
	}
	tbl := makeTableInChat(t, b, chat.ID)

	got, timeFields, err := b.resolveReopenTarget([]string{"1300"}, chat.ID)
	if err != nil {
		t.Fatalf("单个数字参数不应被当成桌号触发查表失败: %v", err)
	}
	if got.ID != tbl.ID {
		t.Errorf("应回退到本群最新一桌 #%d，实际 #%d", tbl.ID, got.ID)
	}
	if len(timeFields) != 1 || timeFields[0] != "1300" {
		t.Errorf("单参数应原样交给时间解析，实际 %v", timeFields)
	}
}

// 跨群桌号必须拒绝：群B 的团主不能拿群A 的桌号重开，否则可以任意重开别群的桌。
func TestResolveReopenTargetRejectsCrossChatID(t *testing.T) {
	b := newTestBot(t)
	chatA, err := b.DB.GetOrCreateChat(-uniqID(), "重开跨群A")
	if err != nil {
		t.Fatal(err)
	}
	chatB, err := b.DB.GetOrCreateChat(-uniqID(), "重开跨群B")
	if err != nil {
		t.Fatal(err)
	}
	tblInA := makeTableInChat(t, b, chatA.ID)

	if _, _, err := b.resolveReopenTarget(
		[]string{strconv.FormatInt(tblInA.ID, 10), "13:00"}, chatB.ID); err == nil {
		t.Fatal("群B 用群A 的桌号执行 /reopen 应被拒绝")
	}
}

// 本群暂无任何餐桌时应给出清晰错误，而非 panic。
func TestResolveReopenTargetRejectsEmptyChat(t *testing.T) {
	b := newTestBot(t)
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "空群重开测试")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.resolveReopenTarget([]string{"13:00"}, chat.ID); err == nil {
		t.Error("本群没有任何餐桌时应报错")
	}
}
