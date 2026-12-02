package domain

import (
	"bufio"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// 周盒饭默认单价（比索）。店家按固定价供应，不随菜品组合浮动。
var DefaultComboPrice = decimal.RequireFromString("260.00")

var weekdayNames = map[string]int{
	"周一": 1, "周二": 2, "周三": 3, "周四": 4, "周五": 5, "周六": 6, "周日": 7,
	"星期一": 1, "星期二": 2, "星期三": 3, "星期四": 4, "星期五": 5, "星期六": 6, "星期日": 7,
}

// dishCodeRx strips the shop's internal item codes (H18, Q31, C14, T3 …) that
// prefix each dish name in the source file but mean nothing to diners.
var dishCodeRx = regexp.MustCompile(`^[A-Z]+\d+\s*`)

// ParsedCombo is the result of reading a weekly boxed-meal file.
type ParsedCombo struct {
	Title string // 首行标题，如「【回家湘 一周盒饭订单】2荤1素+例汤」
	Note  string // 规格说明，如「2荤1素+例汤」
	Days  []ParsedComboDay
}

type ParsedComboDay struct {
	Weekday int
	Dishes  []string
}

// ParseComboFile reads the pipe-delimited weekly menu, e.g.
//
//	【回家湘 一周盒饭订单】2荤1素+例汤
//	星期 | 荤菜① | 荤菜② | 素菜 | 例汤
//	周二 | H18 湘味粉蒸肉 | Q31 香干回锅肉 | C14 酸辣大白菜 | T3 荷包蛋丝瓜汤
//
// The header and separator rows are skipped; item codes are stripped.
func ParseComboFile(content string) (*ParsedCombo, error) {
	out := &ParsedCombo{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// 标题行
		if strings.HasPrefix(line, "【") {
			out.Title = line
			if i := strings.Index(line, "】"); i >= 0 {
				out.Note = strings.TrimSpace(line[i+len("】"):])
			}
			continue
		}
		// 分隔线
		if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "===") {
			continue
		}

		cols := splitComboRow(line)
		if len(cols) < 2 {
			continue
		}
		wd, ok := weekdayNames[cols[0]]
		if !ok {
			continue // 表头行（"星期 | 荤菜① | …"）在此被跳过
		}

		dishes := make([]string, 0, len(cols)-1)
		for _, c := range cols[1:] {
			if d := cleanDishName(c); d != "" {
				dishes = append(dishes, d)
			}
		}
		if len(dishes) == 0 {
			continue
		}
		out.Days = append(out.Days, ParsedComboDay{Weekday: wd, Dishes: dishes})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(out.Days) == 0 {
		return nil, fmt.Errorf("未解析到任何供应日，请检查文件格式")
	}
	return out, nil
}

// splitComboRow splits on both ASCII and full-width vertical bars.
func splitComboRow(line string) []string {
	line = strings.ReplaceAll(line, "｜", "|")
	parts := strings.Split(line, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// cleanDishName removes the leading item code and surrounding whitespace.
func cleanDishName(s string) string {
	return strings.TrimSpace(dishCodeRx.ReplaceAllString(strings.TrimSpace(s), ""))
}

// WeekStartOf returns the Monday of the week containing t, normalised to
// midnight so it can be stored as a DATE.
func WeekStartOf(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7 // Sunday=0 -> 6, Monday=1 -> 0
	d := t.AddDate(0, 0, -offset)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, t.Location())
}

// BuildComboMenu turns a parsed file into a persistable combo for the week
// starting at weekStart (a Monday).
func BuildComboMenu(restaurantID int64, name string, weekStart time.Time,
	price decimal.Decimal, parsed *ParsedCombo) *model.ComboMenu {

	m := &model.ComboMenu{
		RestaurantID: restaurantID,
		Name:         name,
		WeekStart:    weekStart,
		Price:        price,
		Unit:         "份",
		Note:         parsed.Note,
		IsActive:     true,
	}
	for _, d := range parsed.Days {
		m.Days = append(m.Days, model.ComboDay{
			Weekday:   d.Weekday,
			ServeDate: weekStart.AddDate(0, 0, d.Weekday-1),
			Dishes:    strings.Join(d.Dishes, " / "),
			IsActive:  true,
		})
	}
	return m
}

// ComboItemLabel is the single menu entry representing the boxed meal. Daily
// combinations differ, but ordering-wise it is one fixed-price item, so the
// menu carries one line instead of one per weekday.
const ComboItemLabel = "盒饭"

// SyncComboToMenu publishes the week's boxed meal as a single menu entry at
// the front of the menu, so members order it by number like any other dish.
//
// Re-syncing updates the entry in place rather than duplicating it.
func (s *Service) SyncComboToMenu(comboID int64) (int, error) {
	m, err := s.DB.GetComboMenu(comboID)
	if err != nil {
		return 0, fmt.Errorf("盒饭菜单不存在")
	}
	if len(m.Days) == 0 {
		return 0, fmt.Errorf("该盒饭菜单没有供应日")
	}

	// 首次同步才需要给菜单腾位置；已存在则原地更新
	if _, err := s.DB.FindMenuItemByExactName(m.RestaurantID, ComboItemLabel); err != nil {
		if err := s.DB.ShiftMenuSeqs(m.RestaurantID, 1); err != nil {
			return 0, fmt.Errorf("调整菜单序号失败: %w", err)
		}
	}
	if _, err := s.DB.UpsertMenuItemAtSeq(m.RestaurantID, 1, ComboItemLabel, m.Price, m.Unit); err != nil {
		return 0, fmt.Errorf("写入菜单失败: %w", err)
	}

	logx.Info("盒饭已同步到菜单",
		"combo_id", comboID, "restaurant_id", m.RestaurantID, "days", len(m.Days))
	return len(m.Days), nil
}

// FormatComboMenu renders a week's boxed meals for display in chat.
func FormatComboMenu(m *model.ComboMenu) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【%s】%s\n", m.Name, m.Note)
	fmt.Fprintf(&b, "%s/%s\n\n", m.Price.StringFixed(2), m.Unit)
	for _, d := range m.Days {
		fmt.Fprintf(&b, "%s %s\n  %s\n",
			model.WeekdayLabel(d.Weekday), d.ServeDate.Format("01-02"), d.Dishes)
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatComboDay renders a single day's boxed meal.
func FormatComboDay(m *model.ComboMenu, d *model.ComboDay) string {
	return fmt.Sprintf("【%s 盒饭】%s %s\n%s\n%s/%s",
		model.WeekdayLabel(d.Weekday), d.ServeDate.Format("2006-01-02"),
		m.Note, d.Dishes, m.Price.StringFixed(2), m.Unit)
}
