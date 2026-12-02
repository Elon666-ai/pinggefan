package domain

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/repo"
)

// 回执内容依赖 ListUserTableItems 的返回，这里验证金额与份数的计算口径
func TestReceiptLineTotals(t *testing.T) {
	items := []repo.TableItemDetail{
		{MenuItemName: "周二盒饭(09-01)", Price: decimal.RequireFromString("260.00"),
			Unit: "份", Quantity: 2},
		{MenuItemName: "米饭", Price: decimal.RequireFromString("30.00"),
			Unit: "份", Quantity: 1},
	}
	_, persons, grand, qty := BuildSummary(items)

	if qty != 3 {
		t.Errorf("总份数应为 3，实际 %d", qty)
	}
	if got := grand.StringFixed(2); got != "550.00" {
		t.Errorf("小计应为 550.00，实际 %s", got)
	}
	if len(persons) != 1 {
		t.Fatalf("应归并为 1 人，实际 %d", len(persons))
	}
	if got := persons[0].Total.StringFixed(2); got != "550.00" {
		t.Errorf("个人小计应为 550.00，实际 %s", got)
	}
}

// 回执里的截止时间格式要与其他展示一致
func TestReceiptDeadlineFormat(t *testing.T) {
	d := time.Date(2026, 9, 1, 11, 30, 0, 0, time.Local)
	if got := d.Format("01-02 15:04"); got != "09-01 11:30" {
		t.Errorf("截止时间格式应为 09-01 11:30，实际 %s", got)
	}
}

func TestReceiptAmountFormatting(t *testing.T) {
	// 单价 × 份数，两位小数，不能出现浮点误差
	price := decimal.RequireFromString("0.10")
	line := price.Mul(decimal.NewFromInt(3))
	if got := line.StringFixed(2); got != "0.30" {
		t.Errorf("0.10×3 应为 0.30，实际 %s", got)
	}
	if strings.Contains(line.String(), "000000") {
		t.Error("不应出现浮点精度残留")
	}
}
