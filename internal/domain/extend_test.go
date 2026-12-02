package domain

import (
	"testing"
	"time"

	"orderDishBot/internal/model"
)

// 进行中的桌可以修改截止时间，点单不受影响
func TestExtendDeadlineOnOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 2); err != nil {
		t.Fatal(err)
	}

	newDeadline := time.Now().Add(3 * time.Hour)
	fresh, err := f.svc.ExtendDeadline(tbl.ID, newDeadline)
	if err != nil {
		t.Fatalf("修改截止时间失败: %v", err)
	}
	if fresh.Status != model.TableOpen {
		t.Errorf("状态不应改变，实际 %s", fresh.Status)
	}
	if !fresh.Deadline.Equal(newDeadline.Truncate(time.Second)) &&
		fresh.Deadline.Sub(newDeadline).Abs() > time.Second {
		t.Errorf("截止时间应更新为 %v，实际 %v", newDeadline, fresh.Deadline)
	}

	items, err := f.db.ListTableItems(tbl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Errorf("点单记录不应受影响，实际 %d 条", len(items))
	}
}

// 只有进行中的桌能改，已流团的桌要走 /reopen
func TestExtendDeadlineRejectsNonOpenTable(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)
	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	if _, err := f.svc.ExtendDeadline(tbl.ID, time.Now().Add(time.Hour)); err == nil {
		t.Error("已流团的餐桌不应可直接修改截止时间")
	}
}

func TestExtendDeadlineRejectsPastTime(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)

	if _, err := f.svc.ExtendDeadline(tbl.ID, time.Now().Add(-time.Minute)); err == nil {
		t.Error("过去的截止时间应被拒绝")
	}
}

// 缩短截止时间同样允许，团主临时提前收单
func TestExtendDeadlineCanShorten(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 10)

	shorter := time.Now().Add(5 * time.Minute)
	fresh, err := f.svc.ExtendDeadline(tbl.ID, shorter)
	if err != nil {
		t.Fatalf("缩短截止时间失败: %v", err)
	}
	if fresh.Deadline.After(tbl.Deadline) {
		t.Error("新截止时间应早于原截止时间")
	}
}
