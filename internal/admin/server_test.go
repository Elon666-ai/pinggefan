package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"orderDishBot/internal/config"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

const httpTestToken = "999:HTTP-TEST-TOKEN"

// envDSN returns the integration-test DSN, skipping the test when unset.
func envDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	return dsn
}

// newTestServer wires a Server against the MySQL instance in TEST_MYSQL_DSN.
func newTestServer(t *testing.T, adminIDs []int64) (*Server, *repo.DB) {
	t.Helper()
	dsn := envDSN(t)
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{
		Telegram: config.Telegram{BotToken: httpTestToken},
		Admin:    config.Admin{TelegramIDs: adminIDs, BaseURL: "http://127.0.0.1:8090"},
	}
	srv, err := NewServer(db, cfg, "pingefan_test_bot")
	if err != nil {
		t.Fatalf("初始化后台失败: %v", err)
	}
	return srv, db
}

func uniqID() int64 { return time.Now().UnixNano() % 1_000_000_000 }

// authedRequest builds a request carrying a valid session cookie.
func authedRequest(srv *Server, method, path string, telegramID int64) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: srv.signSession(telegramID)})
	return req
}

func TestLoginPageRenders(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/login", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("登录页应返回 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "telegram-widget.js") {
		t.Error("登录页应包含 Telegram Login Widget 脚本")
	}
	if !strings.Contains(body, "pingefan_test_bot") {
		t.Error("登录页应渲染 bot username")
	}
	if !strings.Contains(body, "/auth/telegram") {
		t.Error("登录页应包含回调地址")
	}
}

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	for _, path := range []string{"/", "/tables", "/restaurants"} {
		w := httptest.NewRecorder()
		srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", path, nil))

		if w.Code != http.StatusSeeOther {
			t.Errorf("%s 未登录应 303 跳转，实际 %d", path, w.Code)
		}
		if loc := w.Header().Get("Location"); loc != "/login" {
			t.Errorf("%s 应跳转 /login，实际 %q", path, loc)
		}
	}
}

func TestForgedCookieIsRejected(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "12345.forgedsignature"})

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Errorf("伪造 cookie 应被拒绝并跳转登录，实际 %d", w.Code)
	}
}

func TestTelegramCallbackSetsSession(t *testing.T) {
	srv, _ := newTestServer(t, nil)
	tgID := uniqID()

	payload := signFixtureWith(httpTestToken, map[string]string{
		"id":         strconv.FormatInt(tgID, 10),
		"first_name": "网页用户",
		"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
	})
	q := url.Values{}
	for k, v := range payload {
		q.Set(k, v)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/auth/telegram?"+q.Encode(), nil))

	if w.Code != http.StatusSeeOther {
		t.Fatalf("登录成功应 303 跳转首页，实际 %d，body=%s", w.Code, w.Body.String())
	}

	var session string
	var httpOnly bool
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie {
			session = ck.Value
			httpOnly = ck.HttpOnly
		}
	}
	if session == "" {
		t.Fatal("登录成功应下发会话 cookie")
	}
	if !httpOnly {
		t.Error("会话 cookie 应设置 HttpOnly")
	}
	gotID, ok := srv.parseSession(session)
	if !ok || gotID != tgID {
		t.Errorf("会话应对应 telegram id %d，实际 %d (ok=%v)", tgID, gotID, ok)
	}
}

func TestTelegramCallbackRejectsBadSignature(t *testing.T) {
	srv, _ := newTestServer(t, nil)

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, httptest.NewRequest("GET",
		"/auth/telegram?id=1&auth_date=1&hash=bogus", nil))

	if w.Code == http.StatusSeeOther {
		t.Error("签名无效不应登录成功")
	}
	if !strings.Contains(w.Body.String(), "签名校验失败") {
		t.Errorf("应提示签名校验失败，实际 body=%s", w.Body.String())
	}
}

func TestRestaurantsRequiresAdmin(t *testing.T) {
	srv, db := newTestServer(t, nil) // 无管理员
	tgID := uniqID()
	if _, err := db.GetOrCreateUser(tgID, "普通用户"); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/restaurants", tgID))

	if w.Code != http.StatusForbidden {
		t.Errorf("非管理员访问餐馆管理应 403，实际 %d", w.Code)
	}
}

func TestAdminCanListAndCreateRestaurant(t *testing.T) {
	tgID := uniqID()
	srv, db := newTestServer(t, []int64{tgID})
	if _, err := db.GetOrCreateUser(tgID, "管理员"); err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}

	// 列表页可访问
	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/restaurants", tgID))
	if w.Code != http.StatusOK {
		t.Fatalf("管理员访问餐馆管理应 200，实际 %d", w.Code)
	}

	// 创建餐馆
	name := "后台建的餐馆" + strconv.FormatInt(tgID, 10)
	form := strings.NewReader("name=" + url.QueryEscape(name))
	req := httptest.NewRequest("POST", "/restaurants/create", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: srv.signSession(tgID)})

	w = httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("创建后应 303 跳转，实际 %d", w.Code)
	}

	// 确认已落库：新建餐馆应出现在列表页
	w = httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/restaurants", tgID))
	if !strings.Contains(w.Body.String(), name) {
		t.Error("新建餐馆应出现在列表页")
	}
}

// 账本已迁到团主后台（/leader/bills），平台后台不再提供该路径
func TestLedgerRemovedFromAdminConsole(t *testing.T) {
	srv, db := newTestServer(t, nil)
	tgID := uniqID()
	if _, err := db.GetOrCreateUser(tgID, "普通用户"); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/ledger", tgID))

	if w.Code != http.StatusNotFound {
		t.Errorf("/ledger 应已从平台后台移除（404），实际 %d", w.Code)
	}
}

// 全平台餐桌视图仅限管理员
func TestTablesRequiresAdmin(t *testing.T) {
	srv, db := newTestServer(t, nil) // 无管理员
	tgID := uniqID()
	u, err := db.GetOrCreateUser(tgID, "团主非管理员")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.GrantRole(u.ID, model.RoleLeader); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/tables", tgID))

	if w.Code != http.StatusForbidden {
		t.Errorf("非管理员访问全平台餐桌应 403，实际 %d", w.Code)
	}
}

func TestLogoutClearsSession(t *testing.T) {
	srv, db := newTestServer(t, nil)
	tgID := uniqID()
	if _, err := db.GetOrCreateUser(tgID, "登出用户"); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/logout", tgID))

	if w.Code != http.StatusSeeOther {
		t.Fatalf("登出应 303 跳转，实际 %d", w.Code)
	}
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie && ck.MaxAge >= 0 {
			t.Error("登出应清除会话 cookie")
		}
	}
}

func TestIndexShowsRoleTags(t *testing.T) {
	tgID := uniqID()
	srv, db := newTestServer(t, []int64{tgID})
	u, err := db.GetOrCreateUser(tgID, "多角色用户")
	if err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	if err := db.GrantRole(u.ID, model.RoleLeader); err != nil {
		t.Fatalf("授予团主角色失败: %v", err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/", tgID))

	if w.Code != http.StatusOK {
		t.Fatalf("首页应 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "平台管理员") {
		t.Error("首页应显示管理员标签")
	}
	if !strings.Contains(body, "团主") {
		t.Error("首页应显示团主标签")
	}
}
