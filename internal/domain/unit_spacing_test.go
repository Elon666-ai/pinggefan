package domain

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// 单位以数字开头（如批发菜单常见的 "1kg"、"500g"）时，份数和单位之间必须
// 有分隔符，否则 "x3" + "1kg" 连写成 "x31kg"，看起来像 31 公斤而非 3 份。
func TestOrderTextSeparatesQuantityFromNumericUnit(t *testing.T) {
	t.Helper()
	dishes := []DishTotal{
		{Name: "banana 香蕉", Unit: "1kg", Price: decimal.RequireFromString("100.00"), Quantity: 3},
	}

	table := &model.DiningTable{Name: "测试桌"}
	restaurantText := FormatOrderForRestaurant(table, "果蔬王", dishes, decimal.RequireFromString("300.00"))
	if strings.Contains(restaurantText, "x31kg") {
		t.Errorf("份数与单位之间缺少分隔符，输出包含歧义片段 x31kg：\n%s", restaurantText)
	}
	if !strings.Contains(restaurantText, "x3 1kg") {
		t.Errorf("应输出 \"x3 1kg\"（份数与单位以空格分隔），实际：\n%s", restaurantText)
	}

	summaryText := FormatTableSummary(table, dishes, nil, decimal.RequireFromString("300.00"), 3)
	if strings.Contains(summaryText, "x31kg") {
		t.Errorf("份数与单位之间缺少分隔符，输出包含歧义片段 x31kg：\n%s", summaryText)
	}
}
