package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// 与 store/回家湘/下周盒饭_0831.txt 内容一致
const sampleCombo = `【回家湘 一周盒饭订单】2荤1素+例汤

星期 | 荤菜① | 荤菜② | 素菜 | 例汤
------|------------------|------------------|---------------|----------------
周二 | H18 湘味粉蒸肉 | Q31 香干回锅肉 | C14 酸辣大白菜 | T3 荷包蛋丝瓜汤
周三 | K6 梅菜扣肉 | R18 红油手撕鸡 | C13 手撕包菜 | T9 冬瓜排骨汤
周四 | H9 爆炒酱牛肉 | Q4 外婆菜炒肉 | C1 西红柿炒鸡蛋 | T4 三鲜汤
周五 | H7 土豆烧排骨 | Q1 农家小炒肉 | C10 韭菜炒鸡蛋 | T12 白菜豆腐丸子汤`

func TestParseComboFile(t *testing.T) {
	got, err := ParseComboFile(sampleCombo)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if got.Note != "2荤1素+例汤" {
		t.Errorf("规格说明应为「2荤1素+例汤」，实际 %q", got.Note)
	}
	if len(got.Days) != 4 {
		t.Fatalf("应解析出 4 天，实际 %d", len(got.Days))
	}

	// 表头行「星期 | 荤菜① | …」必须被跳过，不能当成供应日
	for _, d := range got.Days {
		if d.Weekday < 1 || d.Weekday > 7 {
			t.Errorf("星期值非法: %d", d.Weekday)
		}
	}

	first := got.Days[0]
	if first.Weekday != 2 {
		t.Errorf("首日应为周二(2)，实际 %d", first.Weekday)
	}
	want := []string{"湘味粉蒸肉", "香干回锅肉", "酸辣大白菜", "荷包蛋丝瓜汤"}
	if len(first.Dishes) != len(want) {
		t.Fatalf("周二应有 %d 道菜，实际 %d: %v", len(want), len(first.Dishes), first.Dishes)
	}
	for i := range want {
		if first.Dishes[i] != want[i] {
			t.Errorf("周二第 %d 道菜应为 %q，实际 %q（编号未剥离？）", i+1, want[i], first.Dishes[i])
		}
	}
}

// 店家内部编号（H18/Q31/C14/T3）不应出现在菜品名中
func TestParseComboStripsItemCodes(t *testing.T) {
	got, _ := ParseComboFile(sampleCombo)
	for _, d := range got.Days {
		for _, dish := range d.Dishes {
			if dishCodeRx.MatchString(dish) {
				t.Errorf("菜名仍带编号: %q", dish)
			}
		}
	}
}

func TestParseComboFullWidthBar(t *testing.T) {
	src := "【测试】2荤1素\n周一｜A1 红烧肉｜B2 青菜｜C3 例汤"
	got, err := ParseComboFile(src)
	if err != nil {
		t.Fatalf("全角竖线应能解析: %v", err)
	}
	if len(got.Days) != 1 || len(got.Days[0].Dishes) != 3 {
		t.Errorf("解析结果不符: %+v", got.Days)
	}
}

func TestParseComboEmptyFails(t *testing.T) {
	if _, err := ParseComboFile("【只有标题】"); err == nil {
		t.Error("无供应日时应报错")
	}
}

func TestWeekStartOf(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2026-08-31", "2026-08-31"}, // 周一
		{"2026-09-01", "2026-08-31"}, // 周二
		{"2026-09-06", "2026-08-31"}, // 周日
		{"2026-09-07", "2026-09-07"}, // 下周一
	}
	for _, c := range cases {
		in, _ := time.ParseInLocation("2006-01-02", c.in, time.Local)
		got := WeekStartOf(in).Format("2006-01-02")
		if got != c.want {
			t.Errorf("WeekStartOf(%s) = %s，期望 %s", c.in, got, c.want)
		}
	}
}

func TestBuildComboMenuServeDates(t *testing.T) {
	parsed, _ := ParseComboFile(sampleCombo)
	weekStart, _ := time.ParseInLocation("2006-01-02", "2026-08-31", time.Local)

	m := BuildComboMenu(2, "下周盒饭_0831", weekStart, DefaultComboPrice, parsed)

	if m.Price.StringFixed(2) != "260.00" {
		t.Errorf("单价应为 260.00，实际 %s", m.Price)
	}
	if len(m.Days) != 4 {
		t.Fatalf("应有 4 天，实际 %d", len(m.Days))
	}
	// 周一是 8/31，故周二应为 9/1、周五应为 9/4
	expect := map[int]string{2: "2026-09-01", 3: "2026-09-02", 4: "2026-09-03", 5: "2026-09-04"}
	for _, d := range m.Days {
		if got := d.ServeDate.Format("2006-01-02"); got != expect[d.Weekday] {
			t.Errorf("%s 供应日期应为 %s，实际 %s",
				model.WeekdayLabel(d.Weekday), expect[d.Weekday], got)
		}
	}
}

func TestFormatComboMenu(t *testing.T) {
	parsed, _ := ParseComboFile(sampleCombo)
	weekStart, _ := time.ParseInLocation("2006-01-02", "2026-08-31", time.Local)
	m := BuildComboMenu(2, "下周盒饭_0831", weekStart, decimal.RequireFromString("260.00"), parsed)

	out := FormatComboMenu(m)
	for _, want := range []string{"下周盒饭_0831", "2荤1素+例汤", "260.00", "周二", "湘味粉蒸肉"} {
		if !contains(out, want) {
			t.Errorf("输出应包含 %q\n实际:\n%s", want, out)
		}
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
