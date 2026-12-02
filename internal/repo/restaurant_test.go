package repo

import (
	"os"
	"testing"
	"time"
)

// A single user can own several claimed restaurants; the owner console must
// surface all of them.
func TestListRestaurantsByOwnerMultiple(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	db, err := Open(dsn)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer db.Close()

	owner, err := db.GetOrCreateUser(time.Now().UnixNano()%1_000_000_000, "多店店主")
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, 2)
	for _, name := range []string{"多店测试 A", "多店测试 B"} {
		id, err := db.CreateRestaurant(name, owner.ID)
		if err != nil {
			t.Fatalf("建店失败: %v", err)
		}
		if err := db.ClaimRestaurant(id, owner.ID); err != nil {
			t.Fatalf("认领失败: %v", err)
		}
		ids = append(ids, id)
	}

	list, err := db.ListRestaurantsByOwner(owner.ID)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 家店，实际 %d", len(list))
	}
	for i, want := range ids {
		if list[i].ID != want {
			t.Errorf("第 %d 家店应为 %d，实际 %d", i+1, want, list[i].ID)
		}
	}

	n, err := db.CountRestaurantsOwnedBy(owner.ID)
	if err != nil || n != 2 {
		t.Fatalf("CountRestaurantsOwnedBy = %d, %v; 期望 2", n, err)
	}
}
