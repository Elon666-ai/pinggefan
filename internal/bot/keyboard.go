package bot

import (
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/model"
)

// Inline button identifiers. Telegram routes callbacks by these, so they must
// stay stable — renaming one breaks buttons already sitting in chat history.
const (
	btnMenu     = "k_menu"
	btnStatus   = "k_status"
	btnMyTable  = "k_mytable"
	btnCombo    = "k_combo"
	btnBalance  = "k_balance"
	btnBills    = "k_bills"
	btnTx       = "k_tx"
	btnPayto    = "k_payto"
	btnTopup    = "k_topup"
	btnHelp     = "k_help"
	btnPanelCmd = "k_panel"
	btnTopups   = "k_topups"
	btnLedger   = "k_ledger"
)

// groupKeyboard is the button panel shown with group messages: ordering and
// progress only. Wallet actions are private-chat-only, so they appear as a
// deep link rather than a callback that would just refuse.
func (b *Bot) groupKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	rows := []tele.Row{
		m.Row(
			m.Data("📋 查看菜单", btnMenu),
			m.Data("📊 本桌进度", btnStatus),
		),
		m.Row(
			m.Data("📝 我的点单", btnMyTable),
			m.Data("🍱 本周盒饭", btnCombo),
		),
	}
	// 钱包只能私聊，用 URL 按钮直接把人带过去
	if link := b.privateLink("balance"); link != "" {
		rows = append(rows, m.Row(m.URL("💰 我的余额（私聊）", link)))
	}
	m.Inline(rows...)
	return m
}

// privateKeyboard is the panel for private chats: wallet and personal queries.
func (b *Bot) privateKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(
			m.Data("💰 我的余额", btnBalance),
			m.Data("📄 我的账单", btnBills),
		),
		m.Row(
			m.Data("📊 我的流水", btnTx),
			m.Data("🏦 收款账号", btnPayto),
		),
		m.Row(
			m.Data("💳 充值", btnTopup),
			m.Data("❓ 帮助", btnHelp),
		),
	)
	return m
}

// leaderKeyboard adds leader-only actions below the personal ones.
func (b *Bot) leaderKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(
			m.Data("💰 我的余额", btnBalance),
			m.Data("📄 我的账单", btnBills),
		),
		m.Row(
			m.Data("💵 待确认充值", btnTopups),
			m.Data("📒 成员余额", btnLedger),
		),
		m.Row(
			m.Data("🔗 团主后台", btnPanelCmd),
			m.Data("❓ 帮助", btnHelp),
		),
	)
	return m
}

// keyboardFor picks the panel matching where the message is going and who will
// see it. Groups never get wallet callbacks (those refuse outside private
// chat), and only leaders get the leader row.
func (b *Bot) keyboardFor(c tele.Context, u *model.User) *tele.ReplyMarkup {
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		return b.groupKeyboard()
	}
	if isLeader, _ := b.DB.HasRole(u.ID, model.RoleLeader); isLeader {
		return b.leaderKeyboard()
	}
	return b.privateKeyboard()
}

// buttonHandlers maps each inline button to the handler its command uses, so
// button and command paths never diverge. Every button appearing in a panel
// must have an entry here or tapping it does nothing.
func (b *Bot) buttonHandlers() map[string]tele.HandlerFunc {
	return map[string]tele.HandlerFunc{
		// 群内
		btnMenu:    b.handleMenu,
		btnStatus:  b.handleStatus,
		btnMyTable: b.handleMyTable,
		btnCombo:   b.handleCombo,

		// 私聊
		btnBalance: b.handleMyBalance,
		btnBills:   b.handleMyBills,
		btnTx:      b.handleMyTx,
		btnPayto:   b.handlePayTo,
		btnTopup:   b.handleTopupHint,

		btnHelp: b.handleHelp,

		// 团主
		btnTopups:   b.handleTopups,
		btnLedger:   b.handleLedger,
		btnPanelCmd: b.handleLeaderPanel,
	}
}

func (b *Bot) registerButtons() {
	// Dynamic callback data for the daily-set wizard: the unique part is
	// "daily", the payload carries set:/meat:/veg:/qty:/confirm/cancel.
	b.TB.Handle("\f"+dailyCallbackUnique, b.handleDailyCallback)
	for unique, fn := range b.buttonHandlers() {
		b.handleButton(unique, fn)
	}
}

// handleButton registers a callback that reuses an existing command handler.
//
// Two things differ from the command path and both matter:
//
//   - Respond() must be called or Telegram leaves a spinner on the button.
//   - A callback carries no command text, so handlers that branch on
//     payloadOf(c) see the *tapped message's* text instead. Only handlers that
//     take no arguments may be wired here.
func (b *Bot) handleButton(unique string, fn tele.HandlerFunc) {
	b.TB.Handle("\f"+unique, func(c tele.Context) error {
		if err := c.Respond(); err != nil {
			// 仅影响按钮上的加载动画，不该阻断实际操作
			_ = err
		}
		return fn(c)
	})
}
