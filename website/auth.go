package website

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/tgauth"
)

// handleAuthWebApp logs in a Telegram Mini App using its initData.
func (s *Server) handleAuthWebApp(w http.ResponseWriter, r *http.Request) {
	initData := s.readInitData(r)
	if initData == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 initData"})
		return
	}
	auth, err := tgauth.VerifyWebApp(initData, s.cfg.Telegram.BotToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	s.login(w, r, auth, false)
}

// handleAuthTelegram accepts the Telegram Login Widget callback.
//
// Two shapes arrive here:
//   - POST (JSON or form) from the SPA's data-onauth handler: respond with JSON
//     so the page can continue in place.
//   - GET, the widget's legacy data-auth-url flow: a top-level navigation, so
//     after setting cookies we must 302 back into the app instead of dumping
//     JSON into the address bar (which is exactly what looked like a broken
//     "web 界面没进去" — the raw response was being rendered).
func (s *Server) handleAuthTelegram(w http.ResponseWriter, r *http.Request) {
	values := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			values[k] = v[0]
		}
	}
	switch {
	case strings.Contains(r.Header.Get("Content-Type"), "application/json"):
		var obj map[string]any
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&obj); err == nil {
			for k, v := range obj {
				switch t := v.(type) {
				case string:
					values[k] = t
				case float64:
					values[k] = strconv.FormatInt(int64(t), 10)
				case json.Number:
					values[k] = t.String()
				}
			}
		}
	case r.Method == http.MethodPost:
		_ = r.ParseForm()
		for k, v := range r.PostForm {
			if len(v) > 0 {
				values[k] = v[0]
			}
		}
	}

	// GET is the widget's top-level redirect flow.
	redirect := r.Method == http.MethodGet
	auth, err := tgauth.VerifyWidget(values, s.cfg.Telegram.BotToken)
	if err != nil {
		if redirect {
			http.Redirect(w, r, "/?login_error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	s.login(w, r, auth, redirect)
}

// handleAuthDev is a local-only shortcut so the site can be exercised without
// a real Telegram client. Hard-disabled outside APP_ENV=local.
func (s *Server) handleAuthDev(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Env != "local" {
		http.NotFound(w, r)
		return
	}
	s.login(w, r, &tgauth.Auth{ID: 100000001, FirstName: "本地测试用户"}, false)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if ck, err := r.Cookie(sessionCookie); err == nil && ck.Value != "" {
		if sess, err := s.db.GetWebSessionByTokenHash(hashToken(ck.Value)); err == nil {
			_ = s.db.DeleteWebSession(sess.ID)
		}
	}
	s.clearAuthCookies(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// login creates the user if needed, opens a session, and sets cookies. When
// redirect is true (a top-level browser navigation) it 302s back into the app
// after setting cookies; otherwise it returns the session as JSON for fetch().
func (s *Server) login(w http.ResponseWriter, r *http.Request, a *tgauth.Auth, redirect bool) {
	fail := func(status int, msg string) {
		if redirect {
			http.Redirect(w, r, "/?login_error="+url.QueryEscape(msg), http.StatusSeeOther)
			return
		}
		writeJSON(w, status, map[string]string{"error": msg})
	}

	u, err := s.db.GetOrCreateUser(a.ID, a.DisplayName())
	if err != nil {
		fail(http.StatusInternalServerError, "创建用户失败")
		return
	}

	token, err := newToken()
	if err != nil {
		fail(http.StatusInternalServerError, "生成会话失败")
		return
	}
	csrf, err := newToken()
	if err != nil {
		fail(http.StatusInternalServerError, "生成令牌失败")
		return
	}

	ttl := s.cfg.WebSessionTTL()
	if _, err := s.db.CreateWebSession(u.ID, hashToken(token), ttl, clientIP(r), r.UserAgent()); err != nil {
		fail(http.StatusInternalServerError, "保存会话失败")
		return
	}
	s.setSessionCookie(w, token, ttl)
	s.setCSRFCookie(w, csrf, ttl)
	logx.Info("网站登录", "user_id", u.ID, "telegram_user_id", a.ID, "ip", clientIP(r))

	if redirect {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"user": userView(u),
		"csrf": csrf,
	})
}

// readInitData accepts the Mini App payload either as a JSON body field or a
// form value, so both fetch() and plain form posts work.
func (s *Server) readInitData(r *http.Request) string {
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			InitData string `json:"init_data"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err == nil {
			return body.InitData
		}
		return ""
	}
	return r.FormValue("init_data")
}

// userView is the JSON shape shared by /api/auth/* and /api/me.
type userViewT struct {
	ID             int64    `json:"id"`
	TelegramUserID int64    `json:"telegram_user_id"`
	DisplayName    string   `json:"display_name"`
	Phone          string   `json:"phone"`
	CreatedAt      string   `json:"created_at"`
	IsAdmin        bool     `json:"is_admin"`
	Roles          []string `json:"roles"`
}

func userView(u *model.User) userViewT {
	return userViewT{
		ID:             u.ID,
		TelegramUserID: u.TelegramUserID,
		DisplayName:    u.DisplayName,
		Phone:          u.Phone,
		CreatedAt:      u.CreatedAt.Format(time.RFC3339),
	}
}
