package domain

import (
	"strconv"
	"testing"

	"orderDishBot/internal/model"
)

func TestUnclaimReleasesRestaurant(t *testing.T) {
	f := setupFixture(t)

	// fixture 的餐馆已被 owner 认领
	before, err := f.db.GetRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.OwnerUserID == 0 {
		t.Fatal("前置条件：餐馆应已被认领")
	}
	ownerID := before.OwnerUserID
	if err := f.db.GrantRole(ownerID, model.RoleShopOwner); err != nil {
		t.Fatal(err)
	}

	res, err := f.svc.UnclaimRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatalf("取消认领失败: %v", err)
	}
	if res.PreviousOwner == nil || res.PreviousOwner.ID != ownerID {
		t.Error("应返回原店主信息")
	}

	after, err := f.db.GetRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.OwnerUserID != 0 {
		t.Errorf("店主绑定应被清除，实际 %d", after.OwnerUserID)
	}
	if after.Status != model.RestaurantUnclaimed {
		t.Errorf("状态应为 unclaimed，实际 %s", after.Status)
	}

	// 名下已无餐馆，店主角色应撤销
	if !res.RoleRevoked {
		t.Error("原店主名下无其他餐馆，应撤销 shop_owner 角色")
	}
	has, err := f.db.HasRole(ownerID, model.RoleShopOwner)
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Error("shop_owner 角色应已失效")
	}
}

// 取消认领不得影响菜单与历史订单，新店主要能直接接手
func TestUnclaimPreservesMenuAndOrders(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}

	menuBefore, _ := f.db.ListMenuItems(f.restaurant.ID)
	ordersBefore, _ := f.db.ListOrdersByRestaurant(f.restaurant.ID, 10)

	if _, err := f.svc.UnclaimRestaurant(f.restaurant.ID); err != nil {
		t.Fatalf("取消认领失败: %v", err)
	}

	menuAfter, _ := f.db.ListMenuItems(f.restaurant.ID)
	ordersAfter, _ := f.db.ListOrdersByRestaurant(f.restaurant.ID, 10)

	if len(menuAfter) != len(menuBefore) {
		t.Errorf("菜单应保留：前 %d 条，后 %d 条", len(menuBefore), len(menuAfter))
	}
	if len(ordersAfter) != len(ordersBefore) {
		t.Errorf("历史订单应保留：前 %d 条，后 %d 条", len(ordersBefore), len(ordersAfter))
	}
}

// 有未结算餐桌时应告知调用方，便于提示管理员
func TestUnclaimReportsActiveTables(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}

	res, err := f.svc.UnclaimRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.ActiveTables < 1 {
		t.Errorf("应报告存在未结算餐桌，实际 %d", res.ActiveTables)
	}
}

// 取消认领后仍可正常结算既有餐桌
func TestSettlementWorksAfterUnclaim(t *testing.T) {
	f := setupFixture(t)
	tbl := f.openTable(t, 1)

	if _, err := f.db.UpsertTableItem(tbl.ID, f.memberA.ID, f.dishes[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.EvaluateTable(tbl); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.MarkOrderSent(tbl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UnclaimRestaurant(f.restaurant.ID); err != nil {
		t.Fatal(err)
	}

	f.markServing(t, tbl.ID)
	tbl, _ = f.db.GetDiningTable(tbl.ID)
	bills, err := f.svc.SettleTable(tbl)
	if err != nil {
		t.Fatalf("取消认领后结算不应失败: %v", err)
	}
	if len(bills) != 1 {
		t.Fatalf("应生成 1 份账单，实际 %d", len(bills))
	}
	if got := bills[0].Amount.StringFixed(2); got != "38.00" {
		t.Errorf("账单金额应为 38.00，实际 %s", got)
	}
}

func TestUnclaimUnclaimedRestaurantFails(t *testing.T) {
	f := setupFixture(t)
	if _, err := f.svc.UnclaimRestaurant(f.restaurant.ID); err != nil {
		t.Fatal(err)
	}
	// 再次取消应报错
	if _, err := f.svc.UnclaimRestaurant(f.restaurant.ID); err == nil {
		t.Error("对未认领的餐馆再次取消应报错")
	}
}

// 店主名下还有其他餐馆时，不应撤销其 shop_owner 角色
func TestRoleKeptWhenOwningOtherRestaurants(t *testing.T) {
	f := setupFixture(t)
	owner, err := f.db.GetRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	ownerID := owner.OwnerUserID
	if err := f.db.GrantRole(ownerID, model.RoleShopOwner); err != nil {
		t.Fatal(err)
	}

	// 同一店主再认领一家
	secondID, err := f.db.CreateRestaurant("第二家"+strconv.FormatInt(uniq(), 10), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.ClaimRestaurant(secondID, ownerID); err != nil {
		t.Fatal(err)
	}

	res, err := f.svc.UnclaimRestaurant(f.restaurant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.RoleRevoked {
		t.Error("名下仍有餐馆时不应撤销 shop_owner 角色")
	}
	has, err := f.db.HasRole(ownerID, model.RoleShopOwner)
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Error("shop_owner 角色应保留")
	}
}
