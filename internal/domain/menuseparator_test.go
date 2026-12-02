package domain

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func menuItem(seq int64, name, price string) model.MenuItem {
	return model.MenuItem{
		Seq: seq, Name: name,
		Price: decimal.RequireFromString(price), Unit: "份",
	}
}

// 盒饭与单点必须有明确分隔，不能混成一片
func TestMenuSeparatesComboFromDishes(t *testing.T) {
	items := []model.MenuItem{
		menuItem(1, "周二盒饭(09-01)", "260.00"),
		menuItem(2, "周三盒饭(09-02)", "260.00"),
		menuItem(3, "香芹炒牛肉(小份)", "240.00"),
		menuItem(4, "米饭", "30.00"),
	}
	details := map[string]string{
		"周二盒饭(09-01)": "湘味粉蒸肉 / 香干回锅肉",
		"周三盒饭(09-02)": "梅菜扣肉 / 红油手撕鸡",
	}

	pages := FormatMenuPagesWithCombo("回家湘", items, "", details)
	if len(pages) != 1 {
		t.Fatalf("应为 1 页，实际 %d", len(pages))
	}
	out := pages[0]
	t.Logf("渲染结果:\n%s", out)

	if !strings.Contains(out, "每日盒饭") {
		t.Error("应有盒饭区块标题")
	}
	if !strings.Contains(out, "单点菜品") {
		t.Error("应有单点区块标题")
	}

	// 顺序：盒饭标题 -> 盒饭条目 -> 单点标题 -> 单点条目
	iCombo := strings.Index(out, "每日盒饭")
	iBox := strings.Index(out, "周二盒饭")
	iDish := strings.Index(out, "单点菜品")
	iBeef := strings.Index(out, "香芹炒牛肉")
	if !(iCombo < iBox && iBox < iDish && iDish < iBeef) {
		t.Errorf("区块顺序错误: combo=%d box=%d dish=%d beef=%d", iCombo, iBox, iDish, iBeef)
	}

	// 分隔线只应各出现一次，不能每条都插
	if n := strings.Count(out, "每日盒饭"); n != 1 {
		t.Errorf("盒饭标题应只出现 1 次，实际 %d", n)
	}
	if n := strings.Count(out, "单点菜品"); n != 1 {
		t.Errorf("单点标题应只出现 1 次，实际 %d", n)
	}
}

// 没有盒饭时不应出现盒饭标题
func TestMenuWithoutComboHasNoComboHeader(t *testing.T) {
	items := []model.MenuItem{
		menuItem(1, "香芹炒牛肉", "240.00"),
		menuItem(2, "米饭", "30.00"),
	}
	out := FormatMenuPagesWithCombo("回家湘", items, "", nil)[0]

	if strings.Contains(out, "每日盒饭") {
		t.Error("无盒饭时不应出现盒饭区块")
	}
	if !strings.Contains(out, "单点菜品") {
		t.Error("应有单点区块标题")
	}
}

// 分页时每页顶部要重复区块标题，否则第二页开始不知道在看什么
func TestSectionHeaderRepeatsAcrossPages(t *testing.T) {
	items := []model.MenuItem{menuItem(1, "周二盒饭(09-01)", "260.00")}
	details := map[string]string{"周二盒饭(09-01)": "湘味粉蒸肉"}
	for i := 2; i <= 200; i++ {
		items = append(items, menuItem(int64(i),
			"测试菜品名称"+strings.Repeat("字", 8), "240.00"))
	}

	pages := FormatMenuPagesWithCombo("回家湘", items, "", details)
	if len(pages) < 2 {
		t.Fatalf("应分多页，实际 %d", len(pages))
	}
	for i, p := range pages {
		if len([]rune(p)) > TelegramMaxMessage {
			t.Errorf("第 %d 页超长: %d 字符", i+1, len([]rune(p)))
		}
	}
	// 后续页应带上区块标题
	if !strings.Contains(pages[1], "单点菜品") {
		t.Errorf("第 2 页应重复区块标题:\n%s", pages[1][:200])
	}
}

func TestMenuFooterMentionsBothPaths(t *testing.T) {
	items := []model.MenuItem{menuItem(1, "米饭", "30.00")}
	out := FormatMenuPagesWithCombo("回家湘", items, "", nil)[0]
	if !strings.Contains(out, "编号 份数") {
		t.Error("末页应说明下单方式")
	}
}
