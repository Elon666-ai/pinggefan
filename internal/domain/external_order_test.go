package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func TestExternalOrderClosedMessage(t *testing.T) {
	if got := externalOrderClosedMessage(model.TableOpen); !strings.Contains(got, "不能取消") {
		t.Errorf("open message = %q", got)
	}
	for _, s := range []model.TableStatus{model.TableOrderSent, model.TableSupplement, model.TableServing} {
		if got := externalOrderClosedMessage(s); !strings.Contains(got, "派餐") {
			t.Errorf("%s message = %q", s, got)
		}
	}
}

func externalChat(t *testing.T, f *fixture, withMember bool) *model.Chat {
	t.Helper()
	chat, err := f.db.CreatePlatformChat("外部点餐测试团", f.leader.ID, f.leader.ID, "")
	if err != nil {
		t.Fatalf("创建团失败: %v", err)
	}
	if withMember {
		if err := f.db.AddChatMember(chat.ID, f.memberA.ID, "member"); err != nil {
			t.Fatalf("添加成员失败: %v", err)
		}
	}
	return chat
}

func TestExternalOrderSuccessAndDuplicate(t *testing.T) {
	f := setupFixture(t)
	chat := externalChat(t, f, true)
	topup(t, f, "100.00")
	tbl, err := f.svc.OpenTable(OpenTableInput{
		ChatID: chat.ID, LeaderUserID: f.leader.ID, RestaurantID: f.restaurant.ID,
		MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("开桌失败: %v", err)
	}

	res, err := f.svc.PlaceExternalOrder(ExternalOrderInput{
		UserID: f.memberA.ID, ChatID: chat.ID,
		Items: []ExternalOrderItemInput{{Seq: f.dishes[0].Seq, Quantity: 2}},
	})
	if err != nil {
		t.Fatalf("首次点餐失败: %v", err)
	}
	if res.Duplicate || res.TotalQty != 2 || len(res.Items) != 1 {
		t.Fatalf("首次点餐结果不正确: %+v", res)
	}

	again, err := f.svc.PlaceExternalOrder(ExternalOrderInput{
		UserID: f.memberA.ID, ChatID: chat.ID,
		Items: []ExternalOrderItemInput{{MenuItemID: f.dishes[1].ID, Quantity: 5}},
	})
	if err != nil {
		t.Fatalf("重复点餐应返回已有订单: %v", err)
	}
	if !again.Duplicate || again.TotalQty != 2 || len(again.Items) != 1 {
		t.Fatalf("重复点餐不应修改订单: %+v", again)
	}
	if again.Items[0].MenuItemID != f.dishes[0].ID {
		t.Errorf("重复点餐返回的菜品应仍是首次点的菜")
	}

	// 派餐时段再次调用：仍返回原订单，并提示不可更改。
	if err := f.db.SetTableStatus(tbl.ID, model.TableOrderSent, "order_sent_at"); err != nil {
		t.Fatalf("切换派餐状态失败: %v", err)
	}
	dispatch, err := f.svc.PlaceExternalOrder(ExternalOrderInput{
		UserID: f.memberA.ID, ChatID: chat.ID,
		Items: []ExternalOrderItemInput{{MenuItemID: f.dishes[1].ID, Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("派餐时段应返回已有订单: %v", err)
	}
	if !dispatch.Duplicate || !strings.Contains(dispatch.Message, "派餐") {
		t.Fatalf("派餐提示不正确: %+v", dispatch)
	}
}

func TestPlaceOrderAutoJoinsMember(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)
	if _, err := f.svc.PlaceOrder(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatalf("点餐失败: %v", err)
	}
	isMember, err := f.db.IsChatMember(tbl.ChatID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !isMember {
		t.Fatal("普通点餐成功后也应写入 chat_members")
	}
}

func TestExternalOrderAutoJoinsNonMember(t *testing.T) {
	f := setupFixture(t)
	chat := externalChat(t, f, false)
	if _, err := f.svc.OpenTable(OpenTableInput{
		ChatID: chat.ID, LeaderUserID: f.leader.ID, RestaurantID: f.restaurant.ID,
		MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("开桌失败: %v", err)
	}

	res, err := f.svc.PlaceExternalOrder(ExternalOrderInput{
		UserID: f.memberA.ID, ChatID: chat.ID,
		Items: []ExternalOrderItemInput{{Seq: f.dishes[0].Seq, Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("非成员点餐应成功并自动入团: %v", err)
	}
	if res.TotalQty != 1 {
		t.Fatalf("点餐份数不正确: %+v", res)
	}
	isMember, err := f.db.IsChatMember(chat.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !isMember {
		t.Fatal("成功点餐后应写入 chat_members")
	}
}

func TestExternalOrderRejectsDebt(t *testing.T) {
	f := setupFixture(t)
	chat := externalChat(t, f, true)
	wallet, err := f.db.GetOrCreateWallet(f.leader.ID, f.memberA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.db.ApplyWalletChange(wallet.ID, model.TxConsume,
		decimal.RequireFromString("-1.00"), model.RefManual, nil, f.leader.ID, "欠费测试"); err != nil {
		t.Fatalf("制造欠费失败: %v", err)
	}
	if _, err := f.svc.OpenTable(OpenTableInput{
		ChatID: chat.ID, LeaderUserID: f.leader.ID, RestaurantID: f.restaurant.ID,
		MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("开桌失败: %v", err)
	}
	_, err = f.svc.PlaceExternalOrder(ExternalOrderInput{
		UserID: f.memberA.ID, ChatID: chat.ID,
		Items: []ExternalOrderItemInput{{Seq: f.dishes[0].Seq, Quantity: 1}},
	})
	if !errors.Is(err, ErrExternalDebt) {
		t.Fatalf("欠费应被拒绝，实际: %v", err)
	}
}
