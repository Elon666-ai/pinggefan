package domain

import (
	"strings"
	"testing"
	"time"
)

// OpenTable 是 bot 向导与网站共用的开桌入口，校验必须一致。
func TestOpenTableCreatesRound(t *testing.T) {
	f := setupFixture(t)
	chat, err := f.db.GetOrCreateChat(-uniq(), "测试群")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Hour)
	tbl, err := f.svc.OpenTable(OpenTableInput{
		ChatID:       chat.ID,
		LeaderUserID: f.leader.ID,
		RestaurantID: f.restaurant.ID,
		MinQuantity:  3,
		Deadline:     deadline,
	})
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	if tbl.ID == 0 {
		t.Fatal("应返回新餐桌 ID")
	}
	if tbl.Name == "" {
		t.Error("未指定名称时应使用默认桌名")
	}
	if tbl.MinQuantity != 3 {
		t.Errorf("门槛应为 3，实际 %d", tbl.MinQuantity)
	}
}

func TestOpenTableRejectsPastDeadline(t *testing.T) {
	f := setupFixture(t)
	chat, _ := f.db.GetOrCreateChat(-uniq(), "测试群")
	_, err := f.svc.OpenTable(OpenTableInput{
		ChatID:       chat.ID,
		LeaderUserID: f.leader.ID,
		RestaurantID: f.restaurant.ID,
		MinQuantity:  1,
		Deadline:     time.Now().Add(-time.Minute),
	})
	if err == nil {
		t.Error("过去的截止时间应被拒绝")
	}
}

func TestOpenTableRejectsUnclaimedRestaurant(t *testing.T) {
	f := setupFixture(t)
	chat, _ := f.db.GetOrCreateChat(-uniq(), "测试群")
	// 新建一个未认领餐馆
	rid, err := f.db.CreateRestaurant("未认领餐馆", f.leader.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.OpenTable(OpenTableInput{
		ChatID:       chat.ID,
		LeaderUserID: f.leader.ID,
		RestaurantID: rid,
		MinQuantity:  1,
		Deadline:     time.Now().Add(time.Hour),
	})
	if err == nil || !strings.Contains(err.Error(), "认领") {
		t.Errorf("未认领餐馆应被拒绝，实际 %v", err)
	}
}

func TestOpenTableOneOpenPerChatByDefault(t *testing.T) {
	f := setupFixture(t)
	chat, _ := f.db.GetOrCreateChat(-uniq(), "测试群")
	base := OpenTableInput{
		ChatID:       chat.ID,
		LeaderUserID: f.leader.ID,
		RestaurantID: f.restaurant.ID,
		MinQuantity:  1,
		Deadline:     time.Now().Add(time.Hour),
	}
	if _, err := f.svc.OpenTable(base); err != nil {
		t.Fatalf("首桌应开成功: %v", err)
	}
	if _, err := f.svc.OpenTable(base); err == nil {
		t.Error("默认同群只允许一张进行中的桌")
	}

	base.AllowMultipleOpen = true
	if _, err := f.svc.OpenTable(base); err != nil {
		t.Errorf("AllowMultipleOpen=true 时应允许再开一桌: %v", err)
	}
}
