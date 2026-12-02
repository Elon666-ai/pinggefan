package domain

import "testing"

func TestDailySetRequirement(t *testing.T) {
	cases := []struct {
		name string
		meat int
		veg  int
		ok   bool
	}{
		{"两荤一素", 2, 1, true},
		{"两荤两素", 2, 2, true},
		{"三荤一素", 3, 1, true},
		{"米饭", 0, 0, false},
	}
	for _, tc := range cases {
		meat, veg, ok := DailySetRequirement(tc.name)
		if meat != tc.meat || veg != tc.veg || ok != tc.ok {
			t.Errorf("DailySetRequirement(%q) = %d,%d,%v; want %d,%d,%v",
				tc.name, meat, veg, ok, tc.meat, tc.veg, tc.ok)
		}
	}
}
