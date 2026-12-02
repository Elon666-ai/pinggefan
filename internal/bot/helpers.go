package bot

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// payloadOf extracts the argument portion of a command message.
//
// telebot derives Message.Payload with `^(/\w+)(@(\w+))?(\s|$)(.+)?`, whose
// `\s` only matches ASCII whitespace. Chinese IMEs routinely insert a full-width
// space (U+3000) or a non-breaking space (U+00A0) after a command, which makes
// that regex fail and silently yields an empty payload — the user sees
// "用法：..." even though they typed an argument. Parse the raw text ourselves,
// splitting on any Unicode space.
func payloadOf(c tele.Context) string {
	// 按钮回调没有命令行。c.Message() 此时是被点击的那条消息，照常解析会把
	// 公告或菜单正文当成参数，于是 /combo 这类带参命令行为随机。
	if c.Callback() != nil {
		return ""
	}

	raw := strings.TrimSpace(c.Message().Payload)

	if raw == "" {
		// fall back to parsing the raw text ourselves
		text := c.Text()
		if text == "" || !strings.HasPrefix(text, "/") {
			return ""
		}
		idx := strings.IndexFunc(text, unicode.IsSpace)
		if idx < 0 {
			return ""
		}
		raw = strings.TrimSpace(text[idx:])
	}
	return stripPlaceholderBrackets(normalizeSpaces(raw))
}

// stripPlaceholderBrackets removes angle brackets a user may have copied
// verbatim from usage text like "/newrestaurant <餐馆名>". Both ASCII <> and
// the full-width 《》〈〉 variants are handled.
func stripPlaceholderBrackets(s string) string {
	pairs := [][2]string{{"<", ">"}, {"《", "》"}, {"〈", "〉"}, {"＜", "＞"}}
	for _, p := range pairs {
		if strings.HasPrefix(s, p[0]) && strings.HasSuffix(s, p[1]) && len(s) > len(p[0])+len(p[1]) {
			return strings.TrimSpace(s[len(p[0]) : len(s)-len(p[1])])
		}
	}
	return s
}

// normalizeSpaces converts Unicode spaces (full-width, non-breaking, …) to
// plain ASCII spaces so downstream strings.Fields works as expected.
func normalizeSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
}

// payloadFields splits a command payload into whitespace-separated arguments.
func payloadFields(c tele.Context) []string {
	return strings.Fields(payloadOf(c))
}

func (b *Bot) currentUser(c tele.Context) (*model.User, error) {
	s := c.Sender()
	name := strings.TrimSpace(s.FirstName + " " + s.LastName)
	if name == "" {
		name = s.Username
	}
	if name == "" {
		name = fmt.Sprintf("user%d", s.ID)
	}
	u, err := b.DB.GetOrCreateUser(s.ID, name)
	if err != nil {
		return nil, err
	}
	// remember private chat id so we can push notifications later
	if c.Chat() != nil && c.Chat().Type == tele.ChatPrivate && u.TelegramChatID != c.Chat().ID {
		if err := b.DB.SetUserPrivateChat(u.ID, c.Chat().ID); err == nil {
			u.TelegramChatID = c.Chat().ID
		}
	}
	// 一个群只绑定一个团主，成员只要在群里露面（未必已下单）就该能确定归属，
	// 否则要等到第一次成功点单才建钱包，/topup、/mybalance 之前会一直说
	// "还没有关联任何团主"，即使群里其实早已有团主。
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		b.ensureMemberWallet(c.Chat().ID, u.ID)
	}
	return u, nil
}

// ensureMemberWallet creates a zero-balance wallet linking the member to the
// group's bound leader, if one exists and no wallet is there yet. Silently
// no-ops for an unrecorded/unbound group or a lookup/creation error — this
// is a best-effort convenience, not something worth failing the caller's
// command over.
func (b *Bot) ensureMemberWallet(telegramChatID, userID int64) {
	chat, err := b.DB.GetChatByTelegramID(telegramChatID)
	if err != nil || chat.LeaderUserID == 0 {
		return
	}
	if _, err := b.DB.GetOrCreateWallet(chat.LeaderUserID, userID); err != nil {
		logx.Warn("自动建立成员钱包失败", "chat_id", chat.ID, "leader_id", chat.LeaderUserID, "user_id", userID, "err", err.Error())
	}
}

// reconcileWalletFromGroups covers the case ensureMemberWallet can't: a
// member who only ever contacted the bot in private, so no group message of
// theirs ever ran currentUser's group-side linking. /topup, /mybalance etc.
// call this before giving up when the member has zero wallets — it checks
// every group with a bound leader via the Bot API to see whether the member
// actually belongs to one, and links the wallet if so. Skipped entirely
// when b.TB is nil (unit tests) since there's no Bot API to call.
func (b *Bot) reconcileWalletFromGroups(userID, telegramUserID int64) {
	if b.TB == nil {
		return
	}
	chats, err := b.DB.ListBoundChats()
	if err != nil {
		return
	}
	for _, chat := range chats {
		member, err := b.TB.ChatMemberOf(tele.ChatID(chat.TelegramChatID), tele.ChatID(telegramUserID))
		if err != nil {
			continue // 未加群、bot 不在群里、或临时限流，跳过看下一个候选群
		}
		if member.Role == tele.Left || member.Role == tele.Kicked {
			continue
		}
		if _, err := b.DB.GetOrCreateWallet(chat.LeaderUserID, userID); err != nil {
			logx.Warn("私聊场景下补建钱包失败", "chat_id", chat.ID, "leader_id", chat.LeaderUserID, "user_id", userID, "err", err.Error())
			continue
		}
		logx.Info("私聊场景下补建钱包", "chat_id", chat.ID, "leader_id", chat.LeaderUserID, "user_id", userID)
	}
}

func (b *Bot) requireAdmin(c tele.Context) bool {
	if b.Cfg.IsAdmin(c.Sender().ID) {
		return true
	}
	_ = c.Reply("此操作仅限平台管理员。")
	return false
}

func (b *Bot) requireLeader(c tele.Context, u *model.User) bool {
	ok, err := b.DB.HasRole(u.ID, model.RoleLeader)
	if err != nil {
		_ = c.Reply("权限检查失败：" + err.Error())
		return false
	}
	if !ok {
		_ = c.Reply("此操作仅限团主。私聊我发送 /becomeleader 即可成为团主。")
		return false
	}
	return true
}

func requireGroup(c tele.Context) bool {
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		return true
	}
	_ = c.Reply("此命令需在群里使用。")
	return false
}

// requirePrivate rejects money-related commands in groups. It replies with a
// tap-through link that runs the same command in private, so the member
// doesn't have to find the bot and retype it.
func (b *Bot) requirePrivate(c tele.Context) bool {
	if c.Chat() != nil && c.Chat().Type == tele.ChatPrivate {
		return true
	}
	cmd := commandOf(c)
	msg := "此命令涉及金额隐私，请私聊我使用。"
	if b.TB != nil && b.TB.Me != nil && b.TB.Me.Username != "" {
		link := fmt.Sprintf("https://t.me/%s?start=%s", b.TB.Me.Username, startPayloadFor(cmd))
		msg += fmt.Sprintf("\n👉 %s", link)
	}
	_ = c.Reply(msg)
	return false
}

// commandOf extracts the leading /command from a message, without arguments.
func commandOf(c tele.Context) string {
	text := strings.TrimSpace(c.Text())
	if !strings.HasPrefix(text, "/") {
		return ""
	}
	cmd := strings.Fields(text)[0]
	if i := strings.Index(cmd, "@"); i > 0 {
		cmd = cmd[:i] // 去掉 /cmd@botname 的后缀
	}
	return cmd
}

// privateLink builds a deep link that opens a private chat and immediately
// runs the action named by payload. Returns "" when the bot username is
// unknown (Telegram unreachable at startup).
func (b *Bot) privateLink(payload string) string {
	if b.TB == nil || b.TB.Me == nil || b.TB.Me.Username == "" {
		return ""
	}
	return fmt.Sprintf("https://t.me/%s?start=%s", b.TB.Me.Username, payload)
}

// startPayloadFor maps a command to a /start deep-link payload, so tapping the
// link lands the member straight on the answer.
func startPayloadFor(cmd string) string {
	switch cmd {
	case "/mybalance":
		return "balance"
	case "/mybills":
		return "bills"
	case "/mytx":
		return "tx"
	case "/topup":
		return "topup"
	case "/payto":
		return "payto"
	default:
		return "menu"
	}
}

// parseOrderLine parses "1 2" or "红烧肉 2" into an identifier and quantity.
func parseOrderLine(text string) (ident string, qty int64, ok bool) {
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return "", 0, false
	}
	q, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || q <= 0 {
		return "", 0, false
	}
	return fields[0], q, true
}

func (b *Bot) resolveMenuItem(restaurantID int64, ident string) (*model.MenuItem, error) {
	if seq, err := strconv.ParseInt(ident, 10, 64); err == nil {
		if item, err := b.DB.GetMenuItemBySeq(restaurantID, seq); err == nil {
			return item, nil
		}
	}
	return b.DB.FindMenuItemByName(restaurantID, ident)
}

// parseDeadline accepts "HH:MM" (today, or tomorrow if already past) or
// "MM-DD HH:MM" for a specific date.
func parseDeadline(s string) (time.Time, error) {
	now := time.Now()
	loc := now.Location()

	if t, err := time.ParseInLocation("2006-01-02 15:04", s, loc); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("01-02 15:04", s, loc); err == nil {
		return time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc), nil
	}
	t, err := time.ParseInLocation("15:04", s, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("时间格式错误")
	}
	result := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	if result.Before(now) {
		result = result.Add(24 * time.Hour)
	}
	return result, nil
}

// extractMentionedUser returns the User behind a text_mention entity, which is
// the only mention form carrying a resolvable user object. A plain @username
// mention does not, so callers should fall back to "reply to their message".
func extractMentionedUser(c tele.Context) *tele.User {
	if c.Message() == nil {
		return nil
	}
	for _, e := range c.Message().Entities {
		if e.Type == tele.EntityTMention && e.User != nil {
			return e.User
		}
	}
	return nil
}

func randToken() string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
