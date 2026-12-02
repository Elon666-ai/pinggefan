package bot

import (
	"testing"

	tele "gopkg.in/telebot.v3"
)

// uniquesOf collects the callback identifiers of every data button in a panel.
// URL buttons carry no Unique — they open a link instead of calling back.
func uniquesOf(m *tele.ReplyMarkup) []string {
	var out []string
	for _, row := range m.InlineKeyboard {
		for _, btn := range row {
			if btn.Unique != "" {
				out = append(out, btn.Unique)
			}
		}
	}
	return out
}

// 面板里出现、但没注册处理函数的按钮，点了毫无反应，且这类消息会长期留在
// 聊天记录里反复被点。这里把三个面板都过一遍。
func TestEveryPanelButtonHasHandler(t *testing.T) {
	b := &Bot{}
	handlers := b.buttonHandlers()

	panels := map[string]*tele.ReplyMarkup{
		"群内": b.groupKeyboard(),
		"私聊": b.privateKeyboard(),
		"团主": b.leaderKeyboard(),
	}
	for name, m := range panels {
		for _, unique := range uniquesOf(m) {
			if handlers[unique] == nil {
				t.Errorf("%s面板的按钮 %q 没有注册处理函数，点击将无反应", name, unique)
			}
		}
	}
}

// 群里点钱包类按钮只会被 requirePrivate 拒绝，所以群面板不该出现这些回调。
func TestGroupPanelHasNoPrivateOnlyButtons(t *testing.T) {
	b := &Bot{}
	privateOnly := map[string]bool{
		btnBalance: true, btnBills: true, btnTx: true, btnPayto: true,
		btnTopup: true, btnTopups: true, btnLedger: true, btnPanelCmd: true,
	}
	for _, unique := range uniquesOf(b.groupKeyboard()) {
		if privateOnly[unique] {
			t.Errorf("群内面板不应包含仅限私聊的按钮 %q", unique)
		}
	}
}

// 按钮标识写进了聊天记录，改名会让历史消息里的旧按钮失效。
func TestButtonUniquesAreStable(t *testing.T) {
	want := map[string]string{
		btnMenu: "k_menu", btnStatus: "k_status", btnMyTable: "k_mytable",
		btnCombo: "k_combo", btnBalance: "k_balance", btnBills: "k_bills",
		btnTx: "k_tx", btnPayto: "k_payto", btnTopup: "k_topup",
		btnHelp: "k_help", btnPanelCmd: "k_panel", btnTopups: "k_topups",
		btnLedger: "k_ledger",
	}
	for got, expected := range want {
		if got != expected {
			t.Errorf("按钮标识为 %q，期望 %q（改名会使历史消息中的按钮失效）", got, expected)
		}
	}
}
