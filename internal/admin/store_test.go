package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/config"
	"orderDishBot/internal/repo"
)

type storeFixture struct {
	srv     *Server
	db      *repo.DB
	token   string
	tokenID int64
	rstID   int64
	itemID  int64
}

func setupStore(t *testing.T, ttl time.Duration) *storeFixture {
	t.Helper()
	dsn := envDSN(t)
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{
		Telegram: config.Telegram{BotToken: httpTestToken},
		Admin:    config.Admin{BaseURL: "https://example.com", BasePath: "/admin"},
	}
	srv, err := NewServer(db, cfg, "pingefan_test_bot")
	if err != nil {
		t.Fatalf("初始化失败: %v", err)
	}

	admin, err := db.GetOrCreateUser(uniqID(), "店链接管理员")
	if err != nil {
		t.Fatal(err)
	}
	rstID, err := db.CreateRestaurant("门店测试"+time.Now().Format("150405.000000"), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	itemID, err := db.AddMenuItem(rstID, "测试菜", decimal.RequireFromString("50.00"), "份")
	if err != nil {
		t.Fatal(err)
	}

	token := "tok" + time.Now().Format("150405.000000")
	tokenID, err := db.CreateStoreAccessToken(rstID, token, admin.ID, time.Now().Add(ttl))
	if err != nil {
		t.Fatal(err)
	}

	return &storeFixture{srv: srv, db: db, token: token,
		tokenID: tokenID, rstID: rstID, itemID: itemID}
}

// enter 访问带 token 的入口，返回会话 cookie
func (f *storeFixture) enter(t *testing.T) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest("GET", "/admin/store/"+f.token, nil)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	for _, ck := range w.Result().Cookies() {
		if ck.Name == storeSessionCookie && ck.Value != "" {
			return ck
		}
	}
	return nil
}

// 有效链接直接换取会话并跳转菜单页，无需密码
func TestStoreEntryGrantsAccess(t *testing.T) {
	f := setupStore(t, time.Hour)

	req := httptest.NewRequest("GET", "/admin/store/"+f.token, nil)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("有效链接应 303 跳转，实际 %d", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/admin/store/menu" {
		t.Errorf("应跳转菜单页，实际 %q", loc)
	}

	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == storeSessionCookie {
			ck = c
		}
	}
	if ck == nil || ck.Value == "" {
		t.Fatal("应下发会话 cookie")
	}
	if !ck.HttpOnly {
		t.Error("会话 cookie 应为 HttpOnly")
	}
	if ck.Path != "/admin/store" {
		t.Errorf("cookie 应限定 /admin/store 路径，实际 %q", ck.Path)
	}
}

func TestStoreMenuAndEdit(t *testing.T) {
	f := setupStore(t, time.Hour)
	ck := f.enter(t)
	if ck == nil {
		t.Fatal("应获得会话")
	}

	req := httptest.NewRequest("GET", "/admin/store/menu", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("菜单页应 200，实际 %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "测试菜") {
		t.Error("菜单页应列出菜品")
	}

	form := url.Values{
		"action": {"update"}, "id": {itoa64(f.itemID)},
		"name": {"测试菜"}, "price": {"88.00"}, "unit": {"份"},
	}
	req = httptest.NewRequest("POST", "/admin/store/item", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w = httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("修改后应 303，实际 %d", w.Code)
	}
	item, err := f.db.GetMenuItem(f.itemID)
	if err != nil {
		t.Fatal(err)
	}
	if got := item.Price.StringFixed(2); got != "88.00" {
		t.Errorf("价格应改为 88.00，实际 %s", got)
	}
}

func TestStoreInvalidTokenRejected(t *testing.T) {
	f := setupStore(t, time.Hour)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/admin/store/notarealtoken", nil))

	if w.Code == http.StatusSeeOther {
		t.Error("无效 token 不应放行")
	}
	if !strings.Contains(w.Body.String(), "链接无效或已过期") {
		t.Error("应提示链接无效")
	}
}

func TestStoreExpiredTokenRejected(t *testing.T) {
	f := setupStore(t, -time.Minute)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/admin/store/"+f.token, nil))
	if w.Code == http.StatusSeeOther {
		t.Error("过期链接不应放行")
	}
	if !strings.Contains(w.Body.String(), "过期") {
		t.Error("应提示已过期")
	}
}

// 撤销后，已签发的会话必须立即失效
func TestStoreRevokedTokenInvalidatesSession(t *testing.T) {
	f := setupStore(t, time.Hour)
	ck := f.enter(t)
	if ck == nil {
		t.Fatal("应先获得会话")
	}

	if err := f.db.RevokeStoreAccessTokens(f.rstID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/admin/store/menu", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("撤销后现有会话应失效")
	}
}

// 重新生成链接会撤销旧链接，旧会话随之失效
func TestNewLinkInvalidatesOldSession(t *testing.T) {
	f := setupStore(t, time.Hour)
	oldCk := f.enter(t)
	if oldCk == nil {
		t.Fatal("应先获得会话")
	}

	// 模拟管理员重新生成链接
	if err := f.db.RevokeStoreAccessTokens(f.rstID); err != nil {
		t.Fatal(err)
	}
	admin, _ := f.db.GetOrCreateUser(uniqID(), "管理员2")
	newToken := "tok2" + time.Now().Format("150405.000000")
	if _, err := f.db.CreateStoreAccessToken(f.rstID, newToken, admin.ID,
		time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/admin/store/menu", nil)
	req.AddCookie(oldCk)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("生成新链接后旧会话应失效")
	}
}

func TestStoreForgedCookieRejected(t *testing.T) {
	f := setupStore(t, time.Hour)

	req := httptest.NewRequest("GET", "/admin/store/menu", nil)
	req.AddCookie(&http.Cookie{
		Name:  storeSessionCookie,
		Value: itoa64(f.tokenID) + "." + itoa64(time.Now().Add(time.Hour).Unix()) + ".forged",
	})
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("伪造签名的 cookie 应被拒绝")
	}
}

// 门店链接只能操作本店菜品
func TestStoreCannotEditOtherRestaurant(t *testing.T) {
	f := setupStore(t, time.Hour)
	other := setupStore(t, time.Hour)

	ck := f.enter(t)
	if ck == nil {
		t.Fatal("应获得会话")
	}

	form := url.Values{
		"action": {"update"}, "id": {itoa64(other.itemID)},
		"name": {"越权改名"}, "price": {"1.00"}, "unit": {"份"},
	}
	req := httptest.NewRequest("POST", "/admin/store/item", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	item, err := other.db.GetMenuItem(other.itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Name == "越权改名" {
		t.Fatal("不应能修改其他餐馆的菜品")
	}
	if got := item.Price.StringFixed(2); got != "50.00" {
		t.Errorf("其他餐馆价格不应被改动，实际 %s", got)
	}
}

func TestStoreNoSessionRejected(t *testing.T) {
	f := setupStore(t, time.Hour)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/admin/store/menu", nil))
	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("无会话访问应被拒绝")
	}
}

func TestStoreAuditLogRecorded(t *testing.T) {
	f := setupStore(t, time.Hour)
	ck := f.enter(t)

	form := url.Values{"action": {"deactivate"}, "id": {itoa64(f.itemID)}}
	req := httptest.NewRequest("POST", "/admin/store/item", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	logs, err := f.db.ListMenuAuditLogs(f.rstID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatal("菜单变更应写入审计日志")
	}
	if logs[0].Action != "deactivate" {
		t.Errorf("审计动作应为 deactivate，实际 %s", logs[0].Action)
	}
	if !strings.HasPrefix(logs[0].Actor, "token:") {
		t.Errorf("操作者应标记为 token 来源，实际 %s", logs[0].Actor)
	}
}

// 会话有效期不得超过链接本身
func TestSessionNeverOutlivesLink(t *testing.T) {
	f := setupStore(t, 30*time.Minute) // 链接仅剩 30 分钟

	req := httptest.NewRequest("GET", "/admin/store/"+f.token, nil)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	for _, ck := range w.Result().Cookies() {
		if ck.Name != storeSessionCookie {
			continue
		}
		if ck.Expires.After(time.Now().Add(35 * time.Minute)) {
			t.Errorf("会话过期时间不应超过链接本身，实际 %v", ck.Expires)
		}
	}
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
