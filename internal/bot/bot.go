package bot

import (
	"fmt"
	"strings"
	"sync"
	"time"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/config"
	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/notify"
	"orderDishBot/internal/repo"
)

// Notification kinds handled by the bot.
const (
	// notifyKindOrderOwner is the order message to the shop owner. On success
	// its hook marks the table order_sent (idempotently).
	notifyKindOrderOwner = "order_owner"
	// notifyKindSupplementOwner is a post-order supplement line to the shop.
	// No status side effect; it only has to arrive.
	notifyKindSupplementOwner = "supplement_owner"
)

type Bot struct {
	TB  *tele.Bot
	DB  *repo.DB
	Svc *domain.Service
	Cfg *config.Config

	mu     sync.Mutex
	states map[int64]*session // keyed by telegram user id

	// Notifier is the durable outbox. Order deliveries that fail the inline
	// attempt are enqueued here and retried until they land (see doc §9).
	Notifier *notify.Dispatcher
}

// session drives multi-step conversations (menu entry, open-table wizard,
// top-up proof upload, delivery template setup).
type session struct {
	Kind string
	Step int
	Data map[string]string

	RestaurantID int64
	WalletID     int64
	ChatID       int64 // telegram chat where the flow started
}

const (
	sessAddMenu    = "addmenu"
	sessOpenTable  = "opentable"
	sessTopupPhoto = "topup_photo"
	sessTemplate   = "template"
	sessDailyOrder = "daily_order"
)

func New(cfg *config.Config, db *repo.DB) (*Bot, error) {
	tb, err := tele.NewBot(tele.Settings{
		Token:  cfg.Telegram.BotToken,
		Poller: &tele.LongPoller{Timeout: 10 * time.Second},
	})
	if err != nil {
		return nil, err
	}

	b := &Bot{
		TB:     tb,
		DB:     db,
		Svc:    domain.NewService(db),
		Cfg:    cfg,
		states: make(map[int64]*session),
	}
	b.Notifier = notify.New(db, b, cfg.Notify.Interval(), cfg.Notify.MaxAge())
	b.Notifier.RegisterHook(notifyKindOrderOwner, b.onOrderOwnerDelivered)

	tb.Use(b.logMiddleware)
	b.registerHandlers()
	return b, nil
}

// SendTelegram implements notify.Sender using the bot's HTTP client.
func (b *Bot) SendTelegram(chatID int64, text string) error {
	return b.notifyErr(chatID, text)
}

// logMiddleware records every incoming update with who sent it, where, and how
// long handling took. This is the main trail for diagnosing user reports.
func (b *Bot) logMiddleware(next tele.HandlerFunc) tele.HandlerFunc {
	return func(c tele.Context) error {
		start := time.Now()

		attrs := []any{}
		if s := c.Sender(); s != nil {
			attrs = append(attrs, "user_id", s.ID, "user", displayNameOf(s))
		}
		if ch := c.Chat(); ch != nil {
			attrs = append(attrs, "chat_id", ch.ID, "chat_type", string(ch.Type))
			if ch.Title != "" {
				attrs = append(attrs, "chat", ch.Title)
			}
		}
		if text := c.Text(); text != "" {
			attrs = append(attrs, "text", truncate(text, 200))
		}
		if c.Message() != nil && c.Message().Photo != nil {
			attrs = append(attrs, "photo", true)
		}

		err := next(c)

		attrs = append(attrs, "cost_ms", time.Since(start).Milliseconds())
		if err != nil {
			// handler errors are the interesting case: log at error level
			logx.Error("处理消息失败", append(attrs, "err", err.Error())...)
		} else {
			logx.Info("处理消息", attrs...)
		}
		return err
	}
}

func displayNameOf(u *tele.User) string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = u.Username
	}
	return name
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (b *Bot) Start() {
	logx.Info("TG团餐网 bot 已启动", "username", b.TB.Me.Username)
	b.warnIfPrivacyModeOn()
	b.registerCommandMenu()
	b.TB.Start()
}

// warnIfPrivacyModeOn flags the single most common misconfiguration: with
// Telegram's group privacy mode enabled, the bot only receives messages
// starting with "/", so plain replies (wizard answers like "1", order lines
// like "1 2") never arrive and the whole group flow silently breaks.
func (b *Bot) warnIfPrivacyModeOn() {
	if b.TB.Me.CanReadMessages {
		logx.Info("群组隐私模式已关闭，可接收群内全部消息")
		return
	}
	logx.Warn("⚠️ 群组隐私模式仍开启：bot 在群里只能收到 / 开头的命令，" +
		"开桌向导的数字回复与「菜名 份数」点餐都会失效。" +
		"请在 @BotFather → /mybots → Bot Settings → Group Privacy → Turn off，" +
		"然后把 bot 移出群再重新加入使其生效。")
}

func (b *Bot) Stop() {
	b.TB.Stop()
}

// onOrderOwnerDelivered runs after the outbox successfully delivers an order
// to the shop owner. It is idempotent: MarkOrderSentIfSucceeded only fires on
// succeeded -> order_sent, so a duplicate delivery can't reopen the window.
func (b *Bot) onOrderOwnerDelivered(n model.Notification) {
	t, err := b.DB.GetDiningTable(n.RefID)
	if err != nil {
		logx.Warn("outbox 订单回调找不到餐桌", "table_id", n.RefID, "err", err.Error())
		return
	}
	ok, err := b.Svc.MarkOrderSentIfSucceeded(t.ID)
	if err != nil {
		logx.Warn("outbox 订单回调标记已发单失败", "table_id", t.ID, "err", err.Error())
		return
	}
	if !ok {
		return // 已被内联成功或其他投递处理过
	}

	restaurantName := "餐馆"
	if rst, err := b.DB.GetRestaurant(t.RestaurantID); err == nil {
		restaurantName = rst.Name
		if leader, lerr := b.DB.GetUser(t.LeaderUserID); lerr == nil && leader.TelegramChatID != 0 {
			_ = b.notifyErr(leader.TelegramChatID,
				fmt.Sprintf("📋 已发给「%s」的订单副本：\n\n", rst.Name)+n.Payload)
		}
	}

	if chat, cerr := b.DB.GetChatByID(t.ChatID); cerr == nil && chat.TelegramChatID != 0 {
		b.notifyChat(chat.TelegramChatID, fmt.Sprintf("✅ 订单已发送给「%s」。%s",
			restaurantName, b.orderSentFollowUpText(t.ID)))
	}
}

func (b *Bot) getSession(userID int64) (*session, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.states[userID]
	return s, ok
}

func (b *Bot) setSession(userID int64, s *session) {
	if s.Data == nil {
		s.Data = map[string]string{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.states[userID] = s
}

func (b *Bot) clearSession(userID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.states, userID)
}

// notify sends a private message to a user, silently skipping users who have
// never opened a private chat with the bot (Telegram forbids cold outreach).
func (b *Bot) notify(telegramChatID int64, text string) {
	_ = b.notifyErr(telegramChatID, text)
}

// notifyErr sends a private message and reports whether it landed. Callers
// that tell users "sent" must use this — claiming success on a failed send is
// worse than reporting the failure.
func (b *Bot) notifyErr(telegramChatID int64, text string) error {
	if telegramChatID == 0 {
		// 对方从未与 bot 私聊过，Telegram 不允许主动发起会话
		err := fmt.Errorf("对方未与机器人建立私聊")
		logx.Warn("无法私聊推送", "err", err.Error())
		return err
	}
	msg, err := b.TB.Send(&tele.Chat{ID: telegramChatID}, text)
	if err != nil {
		logx.Warn("私聊推送失败", "chat_id", telegramChatID, "err", err.Error())
		return err
	}
	// 成功也记一笔：出现「说发了但没收到」时，凭 message_id 才能判断
	// 是本端没发出去，还是对方那边的问题
	logx.Info("私聊推送成功", "chat_id", telegramChatID, "message_id", msg.ID)
	return nil
}

// NotifyChat implements admin.Notifier so the web console can push Telegram
// messages (e.g. confirming a member's top-up).
func (b *Bot) NotifyChat(telegramChatID int64, text string) {
	b.notifyChat(telegramChatID, text)
}

// notifyChat sends a message to a group chat.
func (b *Bot) notifyChat(telegramChatID int64, text string) {
	if _, err := b.TB.Send(&tele.Chat{ID: telegramChatID}, text); err != nil {
		logx.Warn("群消息推送失败", "chat_id", telegramChatID, "err", err.Error())
	}
}

// NotifyChatPinned implements website.Notifier: it posts an open-table style
// announcement to the group (with the ordering keyboard) and pins it, the same
// as the bot's /opentable. Returns the message id so the caller can record it
// for later unpinning; 0 means nothing was sent.
func (b *Bot) NotifyChatPinned(telegramChatID int64, text string) int64 {
	if telegramChatID == 0 {
		return 0
	}
	msg, err := b.TB.Send(&tele.Chat{ID: telegramChatID}, text, b.groupKeyboard())
	if err != nil {
		logx.Warn("开桌公告推送失败", "chat_id", telegramChatID, "err", err.Error())
		return 0
	}
	b.pinMessage(msg)
	return int64(msg.ID)
}

// pinMessage pins a message, tolerating the common case where the bot lacks
// admin rights in the group. Pinning is a convenience, never a hard failure.
func (b *Bot) pinMessage(msg *tele.Message) bool {
	if msg == nil {
		return false
	}
	if err := b.TB.Pin(msg, tele.Silent); err != nil {
		logx.Warn("置顶失败（通常是机器人缺少群管理员权限）",
			"chat_id", msg.Chat.ID, "message_id", msg.ID, "err", err.Error())
		return false
	}
	logx.Info("已置顶开桌公告", "chat_id", msg.Chat.ID, "message_id", msg.ID)
	return true
}

// unpinMessage removes a pin, ignoring errors: the message may already be
// unpinned or deleted, neither of which warrants surfacing to users.
func (b *Bot) unpinMessage(telegramChatID int64, messageID int) {
	if messageID == 0 {
		return
	}
	if err := b.TB.Unpin(&tele.Chat{ID: telegramChatID}, messageID); err != nil {
		logx.Debug("取消置顶失败", "chat_id", telegramChatID,
			"message_id", messageID, "err", err.Error())
		return
	}
	logx.Info("已取消置顶", "chat_id", telegramChatID, "message_id", messageID)
}
