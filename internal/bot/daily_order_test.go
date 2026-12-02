package bot

import (
	"strings"
	"testing"

	"orderDishBot/internal/model"
)

func TestSplitDailyCodes(t *testing.T) {
	got := splitDailyCodes(" a, B ,,c ")
	if strings.Join(got, ",") != "A,B,C" {
		t.Fatalf("splitDailyCodes = %v", got)
	}
}

func TestDailyNames(t *testing.T) {
	opts := []model.DailyMenuOption{
		{Code: "A", Name: "红烧鱼块"},
		{Code: "B", Name: "土豆烧鸡"},
	}
	got := dailyNames(opts, []string{"A", "B"})
	if !strings.Contains(got, "A 红烧鱼块") || !strings.Contains(got, "B 土豆烧鸡") {
		t.Fatalf("dailyNames = %q", got)
	}
}
