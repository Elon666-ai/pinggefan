package domain

import (
	"testing"
	"time"

	"orderDishBot/internal/model"
)

// /duplicate 的核心场景：桌 #8 那种事故——已经 /refund 变成 cancelled 的桌子，
// 点单要原样搬到一张新桌，源桌状态和历史必须原封不动。
func TestDuplicateTableFromCancelledSource(t *testing.T) {
	f := setupFixture(t)
	src := settleOne(t, f, 2) // 2 份红烧肉(38*2=76)，状态推进到 settled

	if _, err := f.svc.RefundTable(src.ID, f.leader.ID); err != nil {
		t.Fatalf("退款失败: %v", err)
	}
	src, _ = f.db.GetDiningTable(src.ID)
	if src.Status != model.TableCancelled {
		t.Fatalf("前置条件：退款后应为 cancelled，实际 %s", src.Status)
	}

	res, err := f.svc.DuplicateTable(src.ID, time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatalf("复制失败: %v", err)
	}
	if res.Table.ID == src.ID {
		t.Fatal("复制应产生一张全新的桌子，而非复用原桌")
	}
	if res.Table.Status != model.TableOpen {
		t.Errorf("新桌状态应为 open，实际 %s", res.Table.Status)
	}
	if res.Table.MinQuantity != src.MinQuantity {
		t.Errorf("未指定门槛时应沿用源桌 %d，实际 %d", src.MinQuantity, res.Table.MinQuantity)
	}
	if res.KeptQty != 2 {
		t.Errorf("应复制 2 份点单，实际 %d", res.KeptQty)
	}
	if res.People != 1 {
		t.Errorf("应复制 1 人的点单，实际 %d", res.People)
	}

	// 源桌必须原封不动：状态、点单都不受影响
	freshSrc, _ := f.db.GetDiningTable(src.ID)
	if freshSrc.Status != model.TableCancelled {
		t.Errorf("源桌状态不应被复制操作改变，实际 %s", freshSrc.Status)
	}
	srcItems, _ := f.db.ListTableItems(src.ID)
	if len(srcItems) != 1 {
		t.Errorf("源桌点单不应被清空，实际 %d 条", len(srcItems))
	}

	// 新桌点单是独立的一份拷贝
	newItems, _ := f.db.ListTableItems(res.Table.ID)
	if len(newItems) != 1 || newItems[0].Quantity != 2 {
		t.Errorf("新桌点单应为 1 条、数量 2，实际 %+v", newItems)
	}
}

// 门槛可显式覆盖
func TestDuplicateTableOverridesMinQuantity(t *testing.T) {
	f := setupFixture(t)
	src := f.openTable(t, 10)

	res, err := f.svc.DuplicateTable(src.ID, time.Now().Add(time.Hour), 3)
	if err != nil {
		t.Fatalf("复制失败: %v", err)
	}
	if res.Table.MinQuantity != 3 {
		t.Errorf("门槛应被覆盖为 3，实际 %d", res.Table.MinQuantity)
	}
}

// 来源桌没有点单时，新桌应正常开出但为空，而非报错
func TestDuplicateTableWithNoOrders(t *testing.T) {
	f := setupFixture(t)
	src := f.openTable(t, 5)

	res, err := f.svc.DuplicateTable(src.ID, time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatalf("复制空桌不应报错: %v", err)
	}
	if res.KeptQty != 0 || res.People != 0 {
		t.Errorf("空桌复制后应为 0 份 0 人，实际 KeptQty=%d People=%d", res.KeptQty, res.People)
	}
}

// 过去的截止时间应被拒绝，跟 /reopen /extend 一致的校验
func TestDuplicateTableRejectsPastDeadline(t *testing.T) {
	f := setupFixture(t)
	src := f.openTable(t, 5)

	if _, err := f.svc.DuplicateTable(src.ID, time.Now().Add(-time.Minute), 0); err == nil {
		t.Error("过去的截止时间应被拒绝")
	}
}

// 多次复制互不干扰：同一张源桌可以反复复制出多张新桌
func TestDuplicateTableCanRunMultipleTimes(t *testing.T) {
	f := setupFixture(t)
	src := settleOne(t, f, 1)

	res1, err := f.svc.DuplicateTable(src.ID, time.Now().Add(time.Hour), 0)
	if err != nil {
		t.Fatalf("第一次复制失败: %v", err)
	}
	res2, err := f.svc.DuplicateTable(src.ID, time.Now().Add(2*time.Hour), 0)
	if err != nil {
		t.Fatalf("第二次复制失败: %v", err)
	}
	if res1.Table.ID == res2.Table.ID {
		t.Error("两次复制应产生两张不同的桌子")
	}
}
