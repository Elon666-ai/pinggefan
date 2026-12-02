package domain

import (
	"strings"

	"orderDishBot/internal/model"
)

// freeRiceRestaurantName is the only restaurant that gifts rice. The rule is
// specific to 回家湘; other restaurants never get the free-rice line.
const freeRiceRestaurantName = "回家湘"

// FreeRiceCount returns how many complimentary rice portions a 回家湘 order
// earns. Every portion of a qualifying dish or soup gifts one rice; staple
// foods, snacks and drinks are excluded.
func FreeRiceCount(restaurant *model.Restaurant, dishes []DishTotal) int {
	if restaurant == nil || restaurant.Name != freeRiceRestaurantName {
		return 0
	}
	total := 0
	for _, d := range dishes {
		if !freeRiceExcluded(d.Name) {
			total += int(d.Quantity)
		}
	}
	return total
}

// freeRiceExcluded reports whether a 回家湘 menu item does NOT earn free rice:
// 盒饭、炒面、炒粉、炒饭、米饭、面/粉、卤蛋、水饺、蒸饺、包子、饮料，以及
// 煎蛋、凉拌、热卤、泡菜、花生米、米酒汤圆、槟榔等主食与小食。
func freeRiceExcluded(name string) bool {
	for _, kw := range []string{
		"盒饭", "炒面", "炒粉", "炒饭", "米饭", "河粉", "面/粉",
		"卤蛋", "水饺", "蒸饺", "大肉包", "素包", "小笼包",
		"可乐", "雪碧", "芬达", "加多宝", "红牛", "旺仔", "小茗同学",
		"矿泉水", "椰奶", "茶π", "槟榔",
		"煎蛋", "凉拌", "热卤", "泡菜", "花生", "米酒汤圆", "拌猪耳", "拌猪头肉",
	} {
		if strings.Contains(name, kw) {
			return true
		}
	}
	return false
}
