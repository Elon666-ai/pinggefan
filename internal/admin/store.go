package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

const (
	storeSessionCookie = "pgf_store"
	storeSessionTTL    = 4 * time.Hour
)

// storeRoutes registers the token-based menu console. It is deliberately kept
// separate from the Telegram-authenticated admin pages: a store link grants
// access to exactly one restaurant's menu and nothing else.
func (s *Server) storeRoutes(mux *http.ServeMux) {
	mux.HandleFunc(s.path("/store/"), s.handleStoreEntry)
	mux.HandleFunc(s.path("/store/menu"), s.handleStoreMenu)
	mux.HandleFunc(s.path("/store/item"), s.handleStoreItemAction)
	mux.HandleFunc(s.path("/store/logout"), s.handleStoreLogout)
}

// storeSession is signed with the bot token plus the access token's own hash,
// so revoking or rotating the link immediately invalidates issued sessions.
func (s *Server) signStoreSession(tokenID int64, tokenValue string, exp int64) string {
	payload := fmt.Sprintf("%d.%d", tokenID, exp)
	mac := hmac.New(sha256.New, []byte(s.cfg.Telegram.BotToken+tokenValue))
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) parseStoreSession(v string) (tokenID int64, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return 0, false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return 0, false
	}
	tok, err := s.db.GetStoreAccessTokenByID(id)
	if err != nil {
		return 0, false
	}
	// recompute with the stored token value; a revoked/rotated link won't match
	expected := s.signStoreSession(id, tok.Token, exp)
	if !hmac.Equal([]byte(expected), []byte(v)) {
		return 0, false
	}
	if usable, _ := tok.Usable(time.Now()); !usable {
		return 0, false
	}
	return id, true
}

// currentStoreToken resolves the active store session, if any.
func (s *Server) currentStoreToken(r *http.Request) (*model.StoreAccessToken, *model.Restaurant, bool) {
	ck, err := r.Cookie(storeSessionCookie)
	if err != nil {
		return nil, nil, false
	}
	id, ok := s.parseStoreSession(ck.Value)
	if !ok {
		return nil, nil, false
	}
	tok, err := s.db.GetStoreAccessTokenByID(id)
	if err != nil {
		return nil, nil, false
	}
	rst, err := s.db.GetRestaurant(tok.RestaurantID)
	if err != nil {
		return nil, nil, false
	}
	return tok, rst, true
}

type storePage struct {
	Title      string
	Base       string
	Token      string
	Restaurant *model.Restaurant
	Error      string
	Notice     string
	Items      []model.MenuItem
	Inactive   []model.MenuItem
	ExpiresAt  string
	OpenTables int
}

func (s *Server) renderStore(w http.ResponseWriter, name string, d storePage) {
	d.Base = s.basePath
	if err := s.tmpl.ExecuteTemplate(w, name, d); err != nil {
		logx.Error("门店页渲染失败", "template", name, "err", err.Error())
		http.Error(w, "渲染失败", http.StatusInternalServerError)
	}
}

// handleStoreEntry exchanges /store/<token> for a session cookie and redirects
// to the menu. The token is the credential, so possession of the URL is
// sufficient; it is swapped for a cookie immediately so the secret stops
// travelling in the address bar and referrer headers.
func (s *Server) handleStoreEntry(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.URL.Path, s.path("/store/"))
	token = strings.Trim(token, "/")
	if token == "" || strings.Contains(token, "/") {
		http.NotFound(w, r)
		return
	}

	tok, err := s.db.GetStoreAccessToken(token)
	if err != nil {
		// same wording as expired: don't reveal whether a token ever existed
		s.renderStore(w, "store_invalid.html", storePage{
			Title: "链接无效", Error: "链接无效或已过期，请向管理员索取新链接。",
		})
		return
	}
	if usable, reason := tok.Usable(time.Now()); !usable {
		s.renderStore(w, "store_invalid.html", storePage{Title: "链接不可用", Error: reason})
		return
	}
	if _, err := s.db.GetRestaurant(tok.RestaurantID); err != nil {
		http.Error(w, "餐馆不存在", http.StatusInternalServerError)
		return
	}

	if err := s.db.MarkTokenUsed(tok.ID); err != nil {
		logx.Warn("更新令牌使用记录失败", "token_id", tok.ID, "err", err.Error())
	}
	// the session never outlives the link itself
	exp := time.Now().Add(storeSessionTTL)
	if exp.After(tok.ExpiresAt) {
		exp = tok.ExpiresAt
	}
	http.SetCookie(w, &http.Cookie{
		Name:     storeSessionCookie,
		Value:    s.signStoreSession(tok.ID, tok.Token, exp.Unix()),
		Path:     s.path("/store"),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
	})
	logx.Info("门店链接进入", "token_id", tok.ID, "restaurant_id", tok.RestaurantID,
		"ip", clientIP(r), "use_count", tok.UseCount+1)
	http.Redirect(w, r, s.path("/store/menu"), http.StatusSeeOther)
}

func (s *Server) handleStoreLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: storeSessionCookie, Value: "", Path: s.path("/store"), MaxAge: -1,
	})
	http.Redirect(w, r, s.path("/store/menu"), http.StatusSeeOther)
}

func (s *Server) handleStoreMenu(w http.ResponseWriter, r *http.Request) {
	tok, rst, ok := s.currentStoreToken(r)
	if !ok {
		s.renderStore(w, "store_invalid.html", storePage{
			Title: "请重新进入", Error: "会话已失效，请通过管理员提供的链接重新进入。",
		})
		return
	}

	items, err := s.db.ListMenuItems(rst.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	inactive, _ := s.db.ListInactiveMenuItems(rst.ID)
	openTables, _ := s.db.CountOpenTablesByRestaurant(rst.ID)

	s.renderStore(w, "store_menu.html", storePage{
		Title:      rst.Name + " - 菜单管理",
		Restaurant: rst,
		Items:      items,
		Inactive:   inactive,
		ExpiresAt:  tok.ExpiresAt.Format("2006-01-02 15:04"),
		OpenTables: openTables,
		Notice:     r.URL.Query().Get("notice"),
		Error:      r.URL.Query().Get("error"),
	})
}

// handleStoreItemAction applies a single menu edit. All mutations funnel
// through here so every change is authorised and audited consistently.
func (s *Server) handleStoreItemAction(w http.ResponseWriter, r *http.Request) {
	tok, rst, ok := s.currentStoreToken(r)
	if !ok {
		http.Redirect(w, r, s.path("/store/menu"), http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, s.path("/store/menu"), http.StatusSeeOther)
		return
	}

	actor := fmt.Sprintf("token:%d", tok.ID)
	ip := clientIP(r)
	action := r.FormValue("action")

	redirect := func(notice, errMsg string) {
		u := s.path("/store/menu")
		if notice != "" {
			u += "?notice=" + urlQueryEscape(notice)
		} else if errMsg != "" {
			u += "?error=" + urlQueryEscape(errMsg)
		}
		http.Redirect(w, r, u, http.StatusSeeOther)
	}

	switch action {
	case "add":
		name := strings.TrimSpace(r.FormValue("name"))
		unit := strings.TrimSpace(r.FormValue("unit"))
		if unit == "" {
			unit = "份"
		}
		price, err := decimal.NewFromString(strings.TrimSpace(r.FormValue("price")))
		if name == "" || err != nil || price.IsNegative() {
			redirect("", "菜名或价格无效")
			return
		}
		id, err := s.db.AddMenuItem(rst.ID, name, price, unit)
		if err != nil {
			redirect("", "添加失败："+err.Error())
			return
		}
		_ = s.db.LogMenuChange(rst.ID, &id, "create",
			fmt.Sprintf("%s %s/%s", name, price.StringFixed(2), unit), actor, ip)
		logx.Info("门店新增菜品", "restaurant_id", rst.ID, "item_id", id, "name", name, "actor", actor)
		redirect(fmt.Sprintf("已添加「%s」", name), "")

	case "update":
		item, err := s.itemOfRestaurant(r.FormValue("id"), rst.ID)
		if err != nil {
			redirect("", err.Error())
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		unit := strings.TrimSpace(r.FormValue("unit"))
		price, perr := decimal.NewFromString(strings.TrimSpace(r.FormValue("price")))
		if name == "" || perr != nil || price.IsNegative() {
			redirect("", "菜名或价格无效")
			return
		}
		if unit == "" {
			unit = item.Unit
		}
		before := fmt.Sprintf("%s %s/%s", item.Name, item.Price.StringFixed(2), item.Unit)
		if err := s.db.UpdateMenuItem(item.ID, name, price, unit); err != nil {
			redirect("", "修改失败："+err.Error())
			return
		}
		_ = s.db.LogMenuChange(rst.ID, &item.ID, "update",
			fmt.Sprintf("%s → %s %s/%s", before, name, price.StringFixed(2), unit), actor, ip)
		logx.Info("门店修改菜品", "restaurant_id", rst.ID, "item_id", item.ID,
			"before", before, "actor", actor)
		redirect(fmt.Sprintf("已修改「%s」", name), "")

	case "deactivate", "reactivate":
		item, err := s.itemOfRestaurant(r.FormValue("id"), rst.ID)
		if err != nil {
			redirect("", err.Error())
			return
		}
		if action == "deactivate" {
			err = s.db.DeactivateMenuItem(item.ID)
		} else {
			err = s.db.ReactivateMenuItem(item.ID)
		}
		if err != nil {
			redirect("", "操作失败："+err.Error())
			return
		}
		_ = s.db.LogMenuChange(rst.ID, &item.ID, action, item.Name, actor, ip)
		logx.Info("门店菜品上下架", "restaurant_id", rst.ID, "item_id", item.ID,
			"action", action, "actor", actor)
		verb := "已下架"
		if action == "reactivate" {
			verb = "已恢复"
		}
		redirect(fmt.Sprintf("%s「%s」", verb, item.Name), "")

	default:
		redirect("", "未知操作")
	}
}

// itemOfRestaurant loads a dish and verifies it belongs to this restaurant,
// preventing a store link from editing another shop's menu by id guessing.
func (s *Server) itemOfRestaurant(idStr string, restaurantID int64) (*model.MenuItem, error) {
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("菜品 ID 无效")
	}
	item, err := s.db.GetMenuItem(id)
	if err != nil {
		return nil, fmt.Errorf("菜品不存在")
	}
	if item.RestaurantID != restaurantID {
		logx.Warn("门店尝试操作非本店菜品", "item_id", id, "restaurant_id", restaurantID)
		return nil, fmt.Errorf("无权操作该菜品")
	}
	return item, nil
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	return r.RemoteAddr
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }
