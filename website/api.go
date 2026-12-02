package website

import (
	"net/http"
	"strings"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// handleMeta exposes the non-secret bits a browser needs to render the Login
// Widget: the bot username and the callback URL.
//
// The callback must live on the origin the browser is actually on, otherwise
// the widget would post the signed payload to a different host and the session
// cookie would land there instead of on this site. When the site is fronted by
// a reverse proxy (e.g. meituan-api.dyson888.vip -> this backend), that origin
// arrives as X-Forwarded-Host/-Proto; otherwise we fall back to the request
// Host, and finally to the configured admin base URL.
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	scheme := r.Header.Get("X-Forwarded-Proto")
	if scheme == "" {
		if s.secureCookies() {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}

	authURL := strings.TrimRight(s.cfg.Admin.BaseURL, "/") + "/api/auth/telegram"
	if host != "" {
		authURL = scheme + "://" + host + "/api/auth/telegram"
	}
	// bot_id（token 的数字前缀）用于 Telegram.Login.auth 弹窗登录
	botID := ""
	if i := strings.IndexByte(s.cfg.Telegram.BotToken, ':'); i > 0 {
		botID = s.cfg.Telegram.BotToken[:i]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bot_username": s.botUsername,
		"bot_id":       botID,
		"auth_url":     authURL,
		"env":          s.cfg.Env,
	})
}

// meResponse is the bootstrap payload the SPA reads on load.
type meResponse struct {
	User           userViewT `json:"user"`
	IsAdmin        bool      `json:"is_admin"`
	Roles          []string  `json:"roles"`
	IsOwner        bool      `json:"is_owner"`
	OwnerRestID    int64     `json:"owner_restaurant_id"`
	OwnerRestCount int       `json:"owner_restaurant_count"`
	Balance        string    `json:"balance"`
	WalletCnt      int       `json:"wallet_count"`
	ActiveChat     int64     `json:"active_chat_id"`
	CSRF           string    `json:"csrf"`
}

// handleMe returns the logged-in identity, roles, wallet balance and a CSRF
// token for subsequent writes.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	roles := []string{}
	if isLeader, _ := s.db.HasRole(u.ID, model.RoleLeader); isLeader {
		roles = append(roles, "leader")
	}
	if isOwner, _ := s.db.HasRole(u.ID, model.RoleShopOwner); isOwner {
		roles = append(roles, "shop_owner")
	}
	isAdmin := s.cfg.IsAdmin(u.TelegramUserID)
	if isAdmin {
		roles = append(roles, "platform_admin")
	}

	total := decimal.Zero
	walletCnt := 0
	if wallets, err := s.db.ListWalletsByMember(u.ID); err == nil {
		walletCnt = len(wallets)
		for _, wl := range wallets {
			total = total.Add(wl.Balance)
		}
	}

	// 确保客户端拿到可用的 CSRF 令牌（刷新页面后 cookie 可能仍在，但这里统一补发）
	csrf := ""
	if ck, err := r.Cookie(csrfCookie); err == nil {
		csrf = ck.Value
	} else {
		if token, err := newToken(); err == nil {
			csrf = token
			s.setCSRFCookie(w, token, s.cfg.WebSessionTTL())
		}
	}

	ownerRestID := int64(0)
	ownerCount := 0
	if rsts, err := s.db.ListRestaurantsByOwner(u.ID); err == nil && len(rsts) > 0 {
		ownerRestID = rsts[0].ID
		ownerCount = len(rsts)
	}

	v := userView(u)
	v.IsAdmin = isAdmin
	v.Roles = roles
	writeJSON(w, http.StatusOK, meResponse{
		User:           v,
		IsAdmin:        isAdmin,
		Roles:          roles,
		IsOwner:        ownerCount > 0,
		OwnerRestID:    ownerRestID,
		OwnerRestCount: ownerCount,
		Balance:        total.StringFixed(2),
		WalletCnt:      walletCnt,
		ActiveChat:     sess.ActiveChatID,
		CSRF:           csrf,
	})
}
