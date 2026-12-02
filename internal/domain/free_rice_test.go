package domain

import (
	"testing"

	"orderDishBot/internal/model"
)

func TestFreeRiceCount(t *testing.T) {
	restaurant := &model.Restaurant{Name: freeRiceRestaurantName}

	cases := []struct {
		name   string
		dishes []DishTotal
		want   int
	}{
		{"dishes and soup", []DishTotal{
			{Name: "香芹炒牛肉(小份)", Quantity: 2},
			{Name: "冬瓜丸子汤", Quantity: 1},
		}, 3},
		{"excluded staples", []DishTotal{
			{Name: "盒饭", Quantity: 2},
			{Name: "炒面", Quantity: 1},
			{Name: "鸡蛋炒河粉", Quantity: 1},
			{Name: "蛋炒饭", Quantity: 1},
			{Name: "米饭", Quantity: 3},
			{Name: "手工水饺", Quantity: 1},
			{Name: "小笼包", Quantity: 1},
			{Name: "茶叶卤蛋", Quantity: 2},
			{Name: "可乐", Quantity: 2},
		}, 0},
		{"snacks excluded", []DishTotal{
			{Name: "煎蛋", Quantity: 1},
			{Name: "凉拌黄瓜", Quantity: 1},
			{Name: "热卤腐竹", Quantity: 1},
			{Name: "泡菜", Quantity: 1},
			{Name: "油炸花生米", Quantity: 1},
			{Name: "米酒汤圆", Quantity: 1},
		}, 0},
		{"mixed", []DishTotal{
			{Name: "水煮牛肉", Quantity: 1},
			{Name: "可乐", Quantity: 2},
			{Name: "湘味粉蒸肉", Quantity: 1},
		}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FreeRiceCount(restaurant, tc.dishes); got != tc.want {
				t.Errorf("FreeRiceCount() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestFreeRiceCountOtherRestaurant(t *testing.T) {
	restaurant := &model.Restaurant{Name: "陈记.隆江猪脚饭"}
	dishes := []DishTotal{{Name: "隆江猪脚拼肉卷卷", Quantity: 2}}
	if got := FreeRiceCount(restaurant, dishes); got != 0 {
		t.Errorf("其他餐馆不应送米饭，got %d", got)
	}
}
