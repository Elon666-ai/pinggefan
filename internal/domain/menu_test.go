package domain

import (
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func makeItems(n int) []model.MenuItem {
	items := make([]model.MenuItem, 0, n)
	for i := 1; i <= n; i++ {
		items = append(items, model.MenuItem{
			Seq:   int64(i),
			Name:  "测试菜品名称" + strings.Repeat("字", 6),
			Price: decimal.RequireFromString("240.00"),
			Unit:  "份",
		})
	}
	return items
}

// 302 道菜的真实菜单远超 Telegram 单条 4096 字符上限，必须分页
func TestFormatMenuPagesSplitsLargeMenu(t *testing.T) {
	pages := FormatMenuPages("回家湘", makeItems(302), "")
	if len(pages) < 2 {
		t.Fatalf("302 道菜应分成多页，实际 %d 页", len(pages))
	}
	for i, p := range pages {
		if len([]rune(p)) > TelegramMaxMessage {
			t.Errorf("第 %d 页超出上限：%d 字符", i+1, len([]rune(p)))
		}
	}
	t.Logf("302 道菜分为 %d 页", len(pages))
}

func TestFormatMenuPagesKeepsAllItems(t *testing.T) {
	items := makeItems(302)
	pages := FormatMenuPages("回家湘", items, "")
	all := strings.Join(pages, "\n")
	for _, want := range []int64{1, 150, 302} {
		marker := "\n" + itoa(want) + ". "
		if !strings.Contains("\n"+all, marker) {
			t.Errorf("菜单应包含编号 %d", want)
		}
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestFormatMenuPagesSinglePageNoPageLabel(t *testing.T) {
	pages := FormatMenuPages("小店", makeItems(5), "")
	if len(pages) != 1 {
		t.Fatalf("5 道菜应为 1 页，实际 %d 页", len(pages))
	}
	if strings.Contains(pages[0], "第 1 页") {
		t.Error("单页不应显示页码标记")
	}
}

func TestFormatMenuPagesEmpty(t *testing.T) {
	if got := FormatMenuPages("空店", nil, ""); got != nil {
		t.Errorf("无菜品应返回 nil，实际 %v", got)
	}
}

func TestFormatMenuPagesCustomHint(t *testing.T) {
	pages := FormatMenuPages("小店", makeItems(3), "下单：/order 编号 份数")
	last := pages[len(pages)-1]
	if !strings.Contains(last, "/order 编号 份数") {
		t.Error("末页应包含自定义下单提示")
	}
}
