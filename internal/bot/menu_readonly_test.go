package bot

import (
	"testing"

	"orderDishBot/internal/model"
)

func TestPickRestaurant(t *testing.T) {
	list := []model.Restaurant{
		{ID: 10, Name: "回家湘"},
		{ID: 20, Name: "老王面馆"},
		{ID: 30, Name: "Home Kitchen"},
	}

	cases := []struct {
		arg    string
		wantID int64
		wantOK bool
	}{
		{"1", 10, true},
		{"#3", 30, true},
		{"2", 20, true},
		{"回家湘", 10, true},
		{"老王", 20, true},
		{"home kitchen", 30, true},
		{"3", 30, true},
		{"0", 0, false},
		{"4", 0, false},
		{"不存在", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := pickRestaurant(list, tc.arg)
		if ok != tc.wantOK {
			t.Errorf("pickRestaurant(%q) ok = %v, want %v", tc.arg, ok, tc.wantOK)
			continue
		}
		if ok && got.ID != tc.wantID {
			t.Errorf("pickRestaurant(%q) = %d, want %d", tc.arg, got.ID, tc.wantID)
		}
	}
}
