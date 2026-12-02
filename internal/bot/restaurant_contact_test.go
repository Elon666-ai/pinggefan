package bot

import (
	"testing"

	"orderDishBot/internal/model"
)

func TestRestaurantContactLine(t *testing.T) {
	cases := []struct {
		name    string
		contact string
		want    string
	}{
		{"empty", "", ""},
		{"with at", "@zjf688", "下单联络人：@zjf688\n"},
		{"without at", "zjf688", "下单联络人：@zjf688\n"},
		{"spaces", "  @huijiaxiang02qq  ", "下单联络人：@huijiaxiang02qq\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rst := &model.Restaurant{OrderContact: tc.contact}
			if got := restaurantContactLine(rst); got != tc.want {
				t.Errorf("restaurantContactLine() = %q, want %q", got, tc.want)
			}
		})
	}
}
