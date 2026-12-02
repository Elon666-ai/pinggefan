package admin

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"orderDishBot/internal/config"
	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

//go:embed templates/*.html
var templatesFS embed.FS

type Server struct {
	db   *repo.DB
	svc  *domain.Service
	cfg  *config.Config
	tmpl *template.Template
	// botUsername is needed to render the Telegram Login Widget.
	botUsername string
	// basePath is the URL prefix the console is mounted under, e.g. "/admin".
	// Empty means mounted at the root.
	basePath string
	// uploadDir holds leader-uploaded files such as Gcash QR codes.
	uploadDir string
	// notifier pushes Telegram messages for actions taken in the console,
	// e.g. telling a member their top-up was accepted. Optional: the console
	// stays usable when the bot is unreachable.
	notifier Notifier
}

// Notifier sends a Telegram message to a chat.
type Notifier interface {
	NotifyChat(chatID int64, text string)
}

// SetNotifier wires Telegram notifications into the console.
func (s *Server) SetNotifier(n Notifier) { s.notifier = n }

// notify pushes a message, silently skipping when no notifier is configured.
func (s *Server) notify(chatID int64, text string) {
	if s.notifier == nil || chatID == 0 {
		return
	}
	s.notifier.NotifyChat(chatID, text)
}

func NewServer(db *repo.DB, cfg *config.Config, botUsername string) (*Server, error) {
	tmpl, err := template.ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	uploadDir := cfg.Admin.UploadDir
	if uploadDir == "" {
		uploadDir = "uploads"
	}
	return &Server{
		db:          db,
		svc:         domain.NewService(db),
		cfg:         cfg,
		tmpl:        tmpl,
		botUsername: botUsername,
		basePath:    normalizeBasePath(cfg.Admin.BasePath),
		uploadDir:   uploadDir,
	}, nil
}

// normalizeBasePath turns user input like "admin" or "/admin/" into "/admin",
// and treats "/" as "mounted at root".
func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

// path prefixes a console-relative path with the base path.
func (s *Server) path(p string) string { return s.basePath + p }

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	routes := map[string]http.HandlerFunc{
		"/":                     s.handleIndex,
		"/login":                s.handleLogin,
		"/auth/telegram":        s.handleTelegramCallback,
		"/logout":               s.handleLogout,
		"/restaurants":          s.handleRestaurants,
		"/restaurants/create":   s.handleCreateRestaurant,
		"/restaurants/unclaim":  s.handleUnclaimRestaurant,
		"/tables":               s.handleTables,
	}
	for p, h := range routes {
		mux.HandleFunc(s.path(p), h)
	}
	s.storeRoutes(mux)
	s.leaderRoutes(mux)

	// when mounted under a prefix, redirect the bare prefix to its index
	if s.basePath != "" {
		mux.HandleFunc(s.basePath, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, s.path("/"), http.StatusMovedPermanently)
		})
		// nginx forwards the whole host here, so everything outside the
		// console prefix must 404 rather than leak its existence
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	return mux
}

func (s *Server) Start(addr string) error {
	logx.Info("管理后台已启动", "addr", addr, "base_path", s.basePath)
	return http.ListenAndServe(addr, s.accessLog(s.Routes()))
}

// Handler returns the console router with its access log applied, so it can
// be composed with other services (the website) under a top-level mux.
func (s *Server) Handler() http.Handler {
	return s.accessLog(s.Routes())
}

// BasePath is the URL prefix the console is mounted under (empty = root).
func (s *Server) BasePath() string { return s.basePath }

// accessLog records each HTTP request with status, duration and client IP.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		ip := r.Header.Get("X-Real-IP")
		if ip == "" {
			ip = r.RemoteAddr
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"ip", ip,
			"cost_ms", time.Since(start).Milliseconds(),
		}
		if rec.status >= 500 {
			logx.Error("后台请求", attrs...)
		} else if rec.status >= 400 {
			logx.Warn("后台请求", attrs...)
		} else {
			logx.Info("后台请求", attrs...)
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

type pageData struct {
	Title       string
	BotUsername string
	AuthURL     string
	Base        string // URL prefix for links in templates
	User        *model.User
	IsAdmin     bool
	Error       string
	Notice      string
	Data        interface{}
}

func (s *Server) render(w http.ResponseWriter, name string, data pageData) {
	data.BotUsername = s.botUsername
	data.Base = s.basePath
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		logx.Error("模板渲染失败", "template", name, "err", err.Error())
		http.Error(w, "渲染失败", http.StatusInternalServerError)
	}
}

// requireLogin resolves the session user, redirecting to the login page when absent.
func (s *Server) requireLogin(w http.ResponseWriter, r *http.Request) (*model.User, bool) {
	tgID, ok := s.currentTelegramID(r)
	if !ok {
		http.Redirect(w, r, s.path("/login"), http.StatusSeeOther)
		return nil, false
	}
	u, err := s.db.GetUserByTelegramID(tgID)
	if err != nil {
		http.Redirect(w, r, s.path("/login"), http.StatusSeeOther)
		return nil, false
	}
	return u, true
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*model.User, bool) {
	u, ok := s.requireLogin(w, r)
	if !ok {
		return nil, false
	}
	if !s.cfg.IsAdmin(u.TelegramUserID) {
		http.Error(w, "需要平台管理员权限", http.StatusForbidden)
		return nil, false
	}
	return u, true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	authURL := strings.TrimRight(s.cfg.Admin.BaseURL, "/") + s.path("/auth/telegram")
	s.render(w, "login.html", pageData{Title: "登录 - TG团餐网", AuthURL: authURL})
}

func (s *Server) handleTelegramCallback(w http.ResponseWriter, r *http.Request) {
	values := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			values[k] = v[0]
		}
	}
	auth, err := verifyTelegramAuth(values, s.cfg.Telegram.BotToken)
	if err != nil {
		s.render(w, "login.html", pageData{Title: "登录失败", Error: err.Error()})
		return
	}

	name := strings.TrimSpace(auth.FirstName + " " + auth.LastName)
	if name == "" {
		name = auth.Username
	}
	if _, err := s.db.GetOrCreateUser(auth.ID, name); err != nil {
		s.render(w, "login.html", pageData{Title: "登录失败", Error: err.Error()})
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    s.signSession(auth.ID),
		Path:     s.cookiePath(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400,
	})
	http.Redirect(w, r, s.path("/"), http.StatusSeeOther)
}

// cookiePath scopes the session cookie to the console so it isn't sent to
// other applications sharing the same domain.
func (s *Server) cookiePath() string {
	if s.basePath == "" {
		return "/"
	}
	return s.basePath + "/"
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: s.cookiePath(), MaxAge: -1})
	http.Redirect(w, r, s.path("/login"), http.StatusSeeOther)
}

type indexData struct {
	IsShopOwner bool
	IsLeader    bool
	Restaurant  *model.Restaurant
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != s.path("/") {
		http.NotFound(w, r)
		return
	}
	u, ok := s.requireLogin(w, r)
	if !ok {
		return
	}
	isOwner, _ := s.db.HasRole(u.ID, model.RoleShopOwner)
	isLeader, _ := s.db.HasRole(u.ID, model.RoleLeader)

	d := indexData{IsShopOwner: isOwner, IsLeader: isLeader}
	if isOwner {
		if rst, err := s.db.GetRestaurantByOwner(u.ID); err == nil {
			d.Restaurant = rst
		}
	}
	s.render(w, "index.html", pageData{
		Title:   "TG团餐网 管理后台",
		User:    u,
		IsAdmin: s.cfg.IsAdmin(u.TelegramUserID),
		Data:    d,
	})
}

type restaurantRow struct {
	model.Restaurant
	OwnerName    string
	MenuCount    int
	Claimed      bool
	ActiveTables int
}

func (s *Server) handleRestaurants(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListRestaurants()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rows := make([]restaurantRow, 0, len(list))
	for _, rst := range list {
		row := restaurantRow{Restaurant: rst, OwnerName: "未认领"}
		if rst.OwnerUserID != 0 {
			row.Claimed = true
			if owner, err := s.db.GetUser(rst.OwnerUserID); err == nil {
				row.OwnerName = owner.DisplayName
			}
		}
		if items, err := s.db.ListMenuItems(rst.ID); err == nil {
			row.MenuCount = len(items)
		}
		if n, err := s.db.CountActiveTablesByRestaurant(rst.ID); err == nil {
			row.ActiveTables = n
		}
		rows = append(rows, row)
	}
	s.render(w, "restaurants.html", pageData{
		Title:   "餐馆管理",
		User:    u,
		IsAdmin: true,
		Data:    rows,
		Notice:  r.URL.Query().Get("notice"),
		Error:   r.URL.Query().Get("error"),
	})
}

func (s *Server) handleUnclaimRestaurant(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	target := s.path("/restaurants")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("餐馆 ID 无效"), http.StatusSeeOther)
		return
	}

	res, err := s.svc.UnclaimRestaurant(id)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	msg := fmt.Sprintf("已取消「%s」的认领", res.Restaurant.Name)
	if res.PreviousOwner != nil {
		msg += "（原店主：" + res.PreviousOwner.DisplayName + "）"
	}
	if res.ActiveTables > 0 {
		msg += fmt.Sprintf("；注意仍有 %d 桌未结算，原店主将不再收到订单通知", res.ActiveTables)
	}
	http.Redirect(w, r, target+"?notice="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) handleCreateRestaurant(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, s.path("/restaurants"), http.StatusSeeOther)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		http.Redirect(w, r, s.path("/restaurants"), http.StatusSeeOther)
		return
	}
	if _, err := s.db.CreateRestaurant(name, u.ID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, s.path("/restaurants"), http.StatusSeeOther)
}

type tableRow struct {
	model.DiningTable
	StatusLabel    string
	LeaderName     string
	RestaurantName string
}

// handleTables is the platform-wide view of every table. Leaders get their own
// scoped view in the leader console instead.
func (s *Server) handleTables(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var tables []model.DiningTable
	var err error
	if q := r.URL.Query().Get("leader"); q != "" {
		id, perr := strconv.ParseInt(q, 10, 64)
		if perr != nil {
			http.Error(w, "团主 ID 无效", http.StatusBadRequest)
			return
		}
		tables, err = s.db.ListTablesByLeader(id, 100)
	} else {
		tables, err = s.db.ListAllTables(100)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	rows := make([]tableRow, 0, len(tables))
	for _, t := range tables {
		row := tableRow{DiningTable: t, StatusLabel: domain.StatusLabel(t.Status)}
		if leader, err := s.db.GetUser(t.LeaderUserID); err == nil {
			row.LeaderName = leader.DisplayName
		}
		if rst, err := s.db.GetRestaurant(t.RestaurantID); err == nil {
			row.RestaurantName = rst.Name
		}
		rows = append(rows, row)
	}
	s.render(w, "tables.html", pageData{
		Title: "全平台餐桌", User: u, IsAdmin: true, Data: rows,
	})
}
