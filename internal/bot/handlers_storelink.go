package bot

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// storeLinkTTL is how long a generated menu-editing link stays valid.
const storeLinkTTL = 4 * time.Hour

// handleStoreLink issues a time-limited menu editing link for a restaurant.
// Intended for owners who don't use Telegram commands.
//
// The link itself is the credential: 32 bytes of entropy, scoped to one
// restaurant, expiring in 4 hours. Treat the URL as a secret.
func (b *Bot) handleStoreLink(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	if !b.requirePrivate(c) {
		return nil
	}

	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/storelink 餐馆ID\n例如：/storelink 2\n\n用 /restaurants 查看餐馆 ID")
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐馆 ID，应为数字。", arg))
	}
	rst, err := b.DB.GetRestaurant(id)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐馆。", id))
	}

	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	token, err := randomToken()
	if err != nil {
		return c.Reply("生成链接失败：" + err.Error())
	}

	// issuing a new link retires any outstanding one for this restaurant
	if err := b.DB.RevokeStoreAccessTokens(rst.ID); err != nil {
		logx.Warn("撤销旧门店链接失败", "restaurant_id", rst.ID, "err", err.Error())
	}
	expiresAt := time.Now().Add(storeLinkTTL)
	tokenID, err := b.DB.CreateStoreAccessToken(rst.ID, token, u.ID, expiresAt)
	if err != nil {
		return c.Reply("保存链接失败：" + err.Error())
	}

	base := strings.TrimRight(b.Cfg.Admin.BaseURL, "/")
	link := fmt.Sprintf("%s%s/store/%s", base, normalizeBasePathForLink(b.Cfg.Admin.BasePath), token)

	logx.Info("生成门店菜单链接",
		"token_id", tokenID, "restaurant_id", rst.ID, "restaurant", rst.Name,
		"admin_id", u.ID, "expires_at", expiresAt.Format(time.RFC3339))

	return c.Reply(strings.Join([]string{
		fmt.Sprintf("已为「%s」生成菜单管理链接：", rst.Name),
		"",
		link,
		"",
		fmt.Sprintf("有效期至 %s（4 小时）", expiresAt.Format("2006-01-02 15:04")),
		"过期后重新执行 /storelink 生成新的。",
		"",
		"⚠️ 链接本身即凭证，拿到即可改菜单，请勿转发到公开群组。",
		fmt.Sprintf("　 生成新链接会使「%s」的旧链接立即失效。", rst.Name),
		"　 需要提前收回可用 /revokestorelink " + strconv.FormatInt(rst.ID, 10),
	}, "\n"))
}

// normalizeBasePathForLink mirrors the console's base path handling so the
// generated URL matches the route actually served.
func normalizeBasePathForLink(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

// randomToken returns 32 bytes of entropy, url-safe. With no password, this is
// the sole credential, so entropy matters: 256 bits is not guessable.
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// handleAdminPanel hands out a console link. Admins get the platform console
// (Telegram-authenticated); leaders get their own console via a one-time link.
// The two are deliberately separate: a leader must never reach platform-wide
// data, and the admin's secret path must not circulate among leaders.
func (b *Bot) handleAdminPanel(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	if b.Cfg.IsAdmin(u.TelegramUserID) {
		base := strings.TrimRight(b.Cfg.Admin.BaseURL, "/")
		url := base + normalizeBasePathForLink(b.Cfg.Admin.BasePath) + "/"
		return c.Reply(strings.Join([]string{
			"【平台管理后台】",
			"",
			url,
			"",
			"打开后用 Telegram 账号登录，仅配置中的管理员可进入。",
			"路径不公开，请勿转发。",
			"",
			"若您同时是团主，发送 /leaderpanel 获取团主后台链接。",
		}, "\n"))
	}
	return b.replyLeaderPanel(c, u)
}

// handleLeaderPanel issues a link to the leader console.
func (b *Bot) handleLeaderPanel(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	return b.replyLeaderPanel(c, u)
}

func (b *Bot) replyLeaderPanel(c tele.Context, u *model.User) error {
	if !b.requireLeader(c, u) {
		return nil
	}

	token, err := randomToken()
	if err != nil {
		return c.Reply("生成链接失败：" + err.Error())
	}
	// 新链接作废旧链接，避免多条长期有效
	if err := b.DB.RevokeLeaderAccessTokens(u.ID); err != nil {
		logx.Warn("撤销旧团主链接失败", "leader_id", u.ID, "err", err.Error())
	}
	expiresAt := time.Now().Add(storeLinkTTL)
	tokenID, err := b.DB.CreateLeaderAccessToken(u.ID, token, u.ID, expiresAt)
	if err != nil {
		return c.Reply("保存链接失败：" + err.Error())
	}

	base := strings.TrimRight(b.Cfg.Admin.BaseURL, "/")
	link := fmt.Sprintf("%s%s/leader/%s", base, normalizeBasePathForLink(b.Cfg.Admin.BasePath), token)

	logx.Info("生成团主后台链接", "token_id", tokenID, "leader_id", u.ID,
		"expires_at", expiresAt.Format(time.RFC3339))

	return c.Reply(strings.Join([]string{
		"【团主后台】",
		"",
		link,
		"",
		"可查看：收款方式设置、点餐记录、应收记录、成员余额",
		fmt.Sprintf("有效期至 %s（4 小时）", expiresAt.Format("2006-01-02 15:04")),
		"",
		"⚠️ 链接即凭证，请勿转发。重新执行 /leaderpanel 会使旧链接失效。",
	}, "\n"))
}

// handleRevokeStoreLink lets an admin kill outstanding links immediately.
func (b *Bot) handleRevokeStoreLink(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/revokestorelink 餐馆ID\n例如：/revokestorelink 2")
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐馆 ID。", arg))
	}
	rst, err := b.DB.GetRestaurant(id)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐馆。", id))
	}
	if err := b.DB.RevokeStoreAccessTokens(rst.ID); err != nil {
		return c.Reply("撤销失败：" + err.Error())
	}
	logx.Info("撤销门店菜单链接", "restaurant_id", rst.ID, "restaurant", rst.Name)
	return c.Reply(fmt.Sprintf("已撤销「%s」的所有菜单管理链接，现有会话立即失效。", rst.Name))
}
