package domain

import (
	"testing"

	"orderDishBot/internal/model"
)

func TestPaymentAccountDisplayGcashWithNumber(t *testing.T) {
	a := &model.PaymentAccount{
		Method: model.PayGcash, Account: "09171234567", AccountName: "张三",
	}
	got := a.Display()
	for _, want := range []string{"09171234567", "张三", "Gcash"} {
		if !contains(got, want) {
			t.Errorf("Gcash 展示应含 %q，实际:\n%s", want, got)
		}
	}
}

// 上传了收款码时，展示要提示看图片
func TestPaymentAccountDisplayGcashWithQR(t *testing.T) {
	a := &model.PaymentAccount{
		Method: model.PayGcash, QRPath: "qr_1_2.png",
	}
	got := a.Display()
	if !contains(got, "收款码") {
		t.Errorf("有收款码时应提示看图，实际:\n%s", got)
	}
}

func TestPaymentAccountDisplayCash(t *testing.T) {
	a := &model.PaymentAccount{
		Method: model.PayCash, Account: "面交团主", Note: "工作日午休",
	}
	got := a.Display()
	if !contains(got, "面交团主") || !contains(got, "工作日午休") {
		t.Errorf("现金展示不完整:\n%s", got)
	}
}

// 现金未填说明时给出默认措辞，不能显示空白
func TestPaymentAccountDisplayCashFallback(t *testing.T) {
	a := &model.PaymentAccount{Method: model.PayCash}
	if got := a.Display(); !contains(got, "面交团主") {
		t.Errorf("现金未填说明应有默认措辞，实际:\n%s", got)
	}
}

func TestPaymentAccountDisplayOmitsEmptyFields(t *testing.T) {
	a := &model.PaymentAccount{Method: model.PayGcash, Account: "09171234567"}
	got := a.Display()
	if contains(got, "户名") {
		t.Errorf("未设户名时不应显示该行:\n%s", got)
	}
	if contains(got, "备注") {
		t.Errorf("未设备注时不应显示该行:\n%s", got)
	}
}

// USDT 已下线，不应再作为可选方式
func TestUSDTNoLongerActive(t *testing.T) {
	if model.IsActivePayMethod(model.PayUSDT) {
		t.Error("USDT 应已停用")
	}
	for _, m := range model.ActivePayMethods() {
		if m == model.PayUSDT {
			t.Error("可选方式列表不应包含 USDT")
		}
	}
	// 但历史记录仍要能正确显示名称
	if PayMethodLabel(model.PayUSDT) != "USDT" {
		t.Error("历史 USDT 记录仍应正确显示名称")
	}
}

func TestActivePayMethods(t *testing.T) {
	ms := model.ActivePayMethods()
	if len(ms) != 2 {
		t.Fatalf("应有 2 种可选方式，实际 %d", len(ms))
	}
	if ms[0] != model.PayGcash || ms[1] != model.PayCash {
		t.Errorf("顺序应为 gcash, cash，实际 %v", ms)
	}
}
