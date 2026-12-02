package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/config"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

type leaderFixture struct {
	srv      *Server
	db       *repo.DB
	token    string
	leaderID int64
	tgID     int64
}

func setupLeader(t *testing.T, ttl time.Duration) *leaderFixture {
	t.Helper()
	dsn := envDSN(t)
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{
		Telegram: config.Telegram{BotToken: httpTestToken},
		Admin:    config.Admin{BaseURL: "https://example.com", BasePath: "/adm"},
	}
	srv, err := NewServer(db, cfg, "pingefan_test_bot")
	if err != nil {
		t.Fatalf("初始化失败: %v", err)
	}

	tgID := uniqID()
	leader, err := db.GetOrCreateUser(tgID, "团主测试")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.GrantRole(leader.ID, model.RoleLeader); err != nil {
		t.Fatal(err)
	}

	token := "ltok" + time.Now().Format("150405.000000")
	if _, err := db.CreateLeaderAccessToken(leader.ID, token, leader.ID, time.Now().Add(ttl)); err != nil {
		t.Fatal(err)
	}
	return &leaderFixture{srv: srv, db: db, token: token, leaderID: leader.ID, tgID: tgID}
}

func (f *leaderFixture) enter(t *testing.T) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/leader/"+f.token, nil))
	for _, ck := range w.Result().Cookies() {
		if ck.Name == leaderSessionCookie && ck.Value != "" {
			return ck
		}
	}
	return nil
}

func TestLeaderEntryGrantsAccess(t *testing.T) {
	f := setupLeader(t, time.Hour)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/leader/"+f.token, nil))

	if w.Code != http.StatusSeeOther {
		t.Fatalf("有效链接应 303，实际 %d", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/adm/leader/home" {
		t.Errorf("应跳转团主首页，实际 %q", loc)
	}
	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == leaderSessionCookie {
			ck = c
		}
	}
	if ck == nil {
		t.Fatal("应下发团主会话 cookie")
	}
	if ck.Path != "/adm/leader" {
		t.Errorf("cookie 应限定 /adm/leader，实际 %q", ck.Path)
	}
	if !ck.HttpOnly {
		t.Error("cookie 应为 HttpOnly")
	}
}

// 团主链接绝不能访问平台管理页面
func TestLeaderCannotReachAdminPages(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	if ck == nil {
		t.Fatal("应获得会话")
	}

	for _, p := range []string{"/adm/", "/adm/restaurants", "/adm/tables"} {
		req := httptest.NewRequest("GET", p, nil)
		req.AddCookie(ck) // 带着团主 cookie
		w := httptest.NewRecorder()
		f.srv.Routes().ServeHTTP(w, req)

		// 平台后台只认 Telegram 会话，团主 cookie 无效 -> 跳登录
		if w.Code == http.StatusOK {
			t.Errorf("%s 不应对团主开放（返回 200）", p)
		}
	}
}

// 平台管理员的 cookie 也不该直接打开团主后台
func TestAdminCookieCannotReachLeaderPages(t *testing.T) {
	f := setupLeader(t, time.Hour)

	req := httptest.NewRequest("GET", "/adm/leader/home", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: f.srv.signSession(f.tgID)})
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("平台会话不应直接进入团主后台")
	}
}

// store 链接与 leader 链接不能互换使用
func TestStoreTokenCannotOpenLeaderConsole(t *testing.T) {
	f := setupLeader(t, time.Hour)

	admin, _ := f.db.GetOrCreateUser(uniqID(), "管理员")
	rstID, err := f.db.CreateRestaurant("跨用测试"+time.Now().Format("150405.000000"), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	storeToken := "stok" + time.Now().Format("150405.000000")
	if _, err := f.db.CreateStoreAccessToken(rstID, storeToken, admin.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/leader/"+storeToken, nil))
	if w.Code == http.StatusSeeOther {
		t.Error("店主 token 不应能进入团主后台")
	}

	// 反向：团主 token 不能开店主后台
	w = httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/store/"+f.token, nil))
	if w.Code == http.StatusSeeOther {
		t.Error("团主 token 不应能进入店主后台")
	}
}

func TestLeaderPagesRender(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)

	for _, p := range []string{
		"/adm/leader/home", "/adm/leader/accounts",
		"/adm/leader/tables", "/adm/leader/bills",
	} {
		req := httptest.NewRequest("GET", p, nil)
		req.AddCookie(ck)
		w := httptest.NewRecorder()
		f.srv.Routes().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("%s 应 200，实际 %d", p, w.Code)
		}
		if !strings.Contains(w.Body.String(), "团主后台") {
			t.Errorf("%s 应渲染团主后台页面", p)
		}
	}
}

func TestLeaderCanCancelOrderSentTableFromConsole(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	chat, err := f.db.GetOrCreateChat(-uniqID(), "取消测试群")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.db.GetOrCreateUser(uniqID(), "餐馆管理员")
	if err != nil {
		t.Fatal(err)
	}
	restaurantID, err := f.db.CreateRestaurant("取消测试餐馆", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	tableID, err := f.db.CreateDiningTable(&model.DiningTable{
		Name: "未送餐桌", ChatID: chat.ID, LeaderUserID: f.leaderID,
		RestaurantID: restaurantID, MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetTableStatus(tableID, model.TableOrderSent, "order_sent_at"); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"id": {strconv.FormatInt(tableID, 10)}}
	req := httptest.NewRequest("POST", "/adm/leader/tables/cancel", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("取消后应 303，实际 %d", w.Code)
	}
	table, err := f.db.GetDiningTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	if table.Status != model.TableCancelled {
		t.Fatalf("已下单餐桌应可取消，实际状态 %s", table.Status)
	}
}

// 已下单未结算（order_sent）的桌子，团主可从网页重新开放点餐；已保留的点单
// 不受影响，只是把状态改回 open 并换上新的截止时间。
func TestLeaderCanReopenOrderSentTableFromConsole(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	chat, err := f.db.GetOrCreateChat(-uniqID(), "重开测试群")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.db.GetOrCreateUser(uniqID(), "餐馆管理员")
	if err != nil {
		t.Fatal(err)
	}
	restaurantID, err := f.db.CreateRestaurant("重开测试餐馆", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	tableID, err := f.db.CreateDiningTable(&model.DiningTable{
		Name: "已发单桌", ChatID: chat.ID, LeaderUserID: f.leaderID,
		RestaurantID: restaurantID, MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetTableStatus(tableID, model.TableOrderSent, "order_sent_at"); err != nil {
		t.Fatal(err)
	}

	newDeadline := time.Now().Add(3 * time.Hour)
	form := url.Values{
		"id":       {strconv.FormatInt(tableID, 10)},
		"deadline": {newDeadline.Format("2006-01-02T15:04")},
	}
	req := httptest.NewRequest("POST", "/adm/leader/tables/reopen", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("重开后应 303，实际 %d", w.Code)
	}
	table, err := f.db.GetDiningTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	if table.Status != model.TableOpen {
		t.Fatalf("重开后状态应为 open，实际 %s", table.Status)
	}
}

// 进行中（open）的桌子，团主可从网页直接停止点餐——主动停止一律成团下单，
// 不受门槛限制（门槛只在到点自动判定时才决定流团）。
func TestLeaderCanStopOpenTableFromConsole(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	chat, err := f.db.GetOrCreateChat(-uniqID(), "停止点餐测试群")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.db.GetOrCreateUser(uniqID(), "餐馆管理员2")
	if err != nil {
		t.Fatal(err)
	}
	restaurantID, err := f.db.CreateRestaurant("停止点餐测试餐馆", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	tableID, err := f.db.CreateDiningTable(&model.DiningTable{
		Name: "进行中的桌", ChatID: chat.ID, LeaderUserID: f.leaderID,
		RestaurantID: restaurantID, MinQuantity: 100, Deadline: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 远低于门槛（1/100）的一份点单：主动停止仍应成团，而不是流团
	member, err := f.db.GetOrCreateUser(uniqID(), "点餐成员")
	if err != nil {
		t.Fatal(err)
	}
	dishID, err := f.db.AddMenuItem(restaurantID, "测试菜", decimal.NewFromInt(50), "份")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tableID, member.ID, dishID, 1); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"id": {strconv.FormatInt(tableID, 10)}}
	req := httptest.NewRequest("POST", "/adm/leader/tables/stop", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("停止点餐后应 303，实际 %d", w.Code)
	}
	table, err := f.db.GetDiningTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	// 店主未与 bot 私聊，订单无法自动送达，MarkOrderSent 不执行，状态停在
	// succeeded（成团）——关键是绝不能是 failed（流团）。
	if table.Status != model.TableSucceeded {
		t.Fatalf("主动停止点餐应成团（succeeded），实际状态 %s", table.Status)
	}
}

func TestLeaderSetsPaymentAccount(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)

	form := url.Values{
		"method": {"gcash"}, "account": {"09171234567"}, "account_name": {"张三"},
	}
	req := httptest.NewRequest("POST", "/adm/leader/accounts/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("保存后应 303，实际 %d", w.Code)
	}
	a, err := f.db.GetPaymentAccount(f.leaderID, model.PayGcash)
	if err != nil {
		t.Fatalf("应已保存收款方式: %v", err)
	}
	if a.Account != "09171234567" || a.AccountName != "张三" {
		t.Errorf("数据不符: %+v", a)
	}
}

// USDT 不填网络必须被拒，转错链无法挽回
func TestLeaderUSDTRequiresNetwork(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)

	form := url.Values{"method": {"usdt"}, "account": {"TXabc"}, "network": {""}}
	req := httptest.NewRequest("POST", "/adm/leader/accounts/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if _, err := f.db.GetPaymentAccount(f.leaderID, model.PayUSDT); err == nil {
		t.Error("缺少网络时不应保存 USDT 账号")
	}
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "error") {
		t.Errorf("应返回错误提示，实际跳转 %q", loc)
	}
}

func TestLeaderRevokedTokenInvalidatesSession(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)

	if err := f.db.RevokeLeaderAccessTokens(f.leaderID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/adm/leader/home", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("撤销后会话应失效")
	}
}

// 历史桌子行（未展开明细）的份数/金额/人数应使用实时聚合值，而不是成团时
// 写入不再更新的 total_quantity 快照——否则任何发单后的改动都会显示成旧值。
func TestLeaderTablesUsesLiveAggregation(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	chat, err := f.db.GetOrCreateChat(-uniqID(), "补餐统计测试群")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := f.db.GetOrCreateUser(uniqID(), "补餐统计管理员")
	if err != nil {
		t.Fatal(err)
	}
	restaurantID, err := f.db.CreateRestaurant("补餐统计测试餐馆", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	dishID, err := f.db.AddMenuItem(restaurantID, "补餐统计测试菜", decimal.NewFromInt(20), "份")
	if err != nil {
		t.Fatal(err)
	}
	memberA, err := f.db.GetOrCreateUser(uniqID(), "点餐成员A")
	if err != nil {
		t.Fatal(err)
	}
	memberB, err := f.db.GetOrCreateUser(uniqID(), "补餐成员B")
	if err != nil {
		t.Fatal(err)
	}

	tbl := &model.DiningTable{
		Name: "补餐统计测试桌", ChatID: chat.ID, LeaderUserID: f.leaderID,
		RestaurantID: restaurantID, MinQuantity: 1, Deadline: time.Now().Add(time.Hour),
	}
	tableID, err := f.db.CreateDiningTable(tbl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpsertTableItem(tableID, memberA.ID, dishID, 2); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.db.GetDiningTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.svc.CloseTableManually(fresh); err != nil {
		t.Fatalf("成团失败: %v", err)
	}
	if err := f.srv.svc.MarkOrderSent(tableID); err != nil {
		t.Fatalf("标记已下单失败: %v", err)
	}
	// 发单后直接追加点单（模拟任何未刷新 total_quantity 快照的改动）
	if _, err := f.db.UpsertTableItem(tableID, memberB.ID, dishID, 3); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/adm/leader/tables", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	// 未展开明细的历史桌子行也应显示实时聚合的份数（2+3=5）
	if !strings.Contains(body, "5/1") {
		t.Errorf("历史列表应显示实时聚合的份数 5/1，未在响应中找到")
	}

	// total_quantity 快照仍是成团时的 2（未刷新），证明列表用的是实时聚合
	snap, err := f.db.GetDiningTable(tableID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.TotalQuantity != 2 {
		t.Errorf("份数快照应仍为成团时的 2，实际 %d", snap.TotalQuantity)
	}
}

func TestLeaderExpiredTokenRejected(t *testing.T) {
	f := setupLeader(t, -time.Minute)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/leader/"+f.token, nil))
	if w.Code == http.StatusSeeOther {
		t.Error("过期链接不应放行")
	}
	if !strings.Contains(w.Body.String(), "过期") {
		t.Error("应提示已过期")
	}
}
