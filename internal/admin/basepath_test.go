package admin

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"orderDishBot/internal/config"
	"orderDishBot/internal/repo"
)

func TestNormalizeBasePath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"/", ""},
		{"/admin", "/admin"},
		{"admin", "/admin"},
		{"/admin/", "/admin"},
		{"  /admin  ", "/admin"},
		{"/a/b/", "/a/b"},
	}
	for _, c := range cases {
		if got := normalizeBasePath(c.in); got != c.want {
			t.Errorf("normalizeBasePath(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

// newPrefixedServer builds a console mounted under /admin.
func newPrefixedServer(t *testing.T, adminIDs []int64) (*Server, *repo.DB) {
	t.Helper()
	dsn := envDSN(t)
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{
		Telegram: config.Telegram{BotToken: httpTestToken},
		Admin: config.Admin{
			TelegramIDs: adminIDs,
			BaseURL:     "https://pinggefan.yygame.biz",
			BasePath:    "/admin",
		},
	}
	srv, err := NewServer(db, cfg, "pingefan_test_bot")
	if err != nil {
		t.Fatalf("初始化后台失败: %v", err)
	}
	return srv, db
}

func TestBasePathRoutesAndRedirects(t *testing.T) {
	srv, db := newPrefixedServer(t, nil)
	h := srv.Routes()

	t.Run("登录页在前缀下", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/admin/login", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("/admin/login 应 200，实际 %d", w.Code)
		}
		// 回调地址必须包含前缀，否则 Telegram 会回调到错误路径
		if body := w.Body.String(); !strings.Contains(body, "/admin/auth/telegram") {
			t.Error("登录组件的回调地址应包含 /admin 前缀")
		}
	})

	t.Run("根路径不再服务", func(t *testing.T) {
		for _, p := range []string{"/", "/login", "/restaurants"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
			if w.Code != http.StatusNotFound {
				t.Errorf("%s 挂前缀后不应服务，实际 %d", p, w.Code)
			}
		}
	})

	// nginx 把整个域名转发过来，前缀外的路径必须 404，
	// 不能因猜测常见路径而暴露后台存在
	t.Run("常见探测路径应404", func(t *testing.T) {
		for _, p := range []string{
			"/administrator", "/wp-admin", "/manage",
			"/console", "/.env", "/api", "/admin2",
		} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
			if w.Code != http.StatusNotFound {
				t.Errorf("%s 应返回 404，实际 %d", p, w.Code)
			}
		}
	})

	t.Run("裸前缀跳转到首页", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/admin", nil))
		if w.Code != http.StatusMovedPermanently {
			t.Fatalf("/admin 应 301 跳转，实际 %d", w.Code)
		}
		if loc := w.Header().Get("Location"); loc != "/admin/" {
			t.Errorf("应跳转 /admin/，实际 %q", loc)
		}
	})

	t.Run("未登录跳转带前缀", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/admin/", nil))
		if w.Code != http.StatusSeeOther {
			t.Fatalf("未登录应 303，实际 %d", w.Code)
		}
		if loc := w.Header().Get("Location"); loc != "/admin/login" {
			t.Errorf("应跳转 /admin/login，实际 %q", loc)
		}
	})

	t.Run("会话cookie限定在前缀下", func(t *testing.T) {
		tgID := uniqID()
		if _, err := db.GetOrCreateUser(tgID, "前缀用户"); err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		payload := signFixtureWith(httpTestToken, map[string]string{
			"id":        strconv.FormatInt(tgID, 10),
			"auth_date": strconv.FormatInt(time.Now().Unix(), 10),
		})
		q := "?"
		for k, v := range payload {
			q += k + "=" + v + "&"
		}

		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/admin/auth/telegram"+q, nil))

		if w.Code != http.StatusSeeOther {
			t.Fatalf("登录应 303，实际 %d，body=%s", w.Code, w.Body.String())
		}
		if loc := w.Header().Get("Location"); loc != "/admin/" {
			t.Errorf("登录后应跳 /admin/，实际 %q", loc)
		}
		for _, ck := range w.Result().Cookies() {
			if ck.Name == sessionCookie && ck.Path != "/admin/" {
				t.Errorf("cookie 路径应限定为 /admin/，实际 %q", ck.Path)
			}
		}
	})

	t.Run("页面内链接带前缀", func(t *testing.T) {
		tgID := uniqID()
		if _, err := db.GetOrCreateUser(tgID, "链接检查"); err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		req := httptest.NewRequest("GET", "/admin/", nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: srv.signSession(tgID)})

		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("首页应 200，实际 %d", w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, `href="/admin/logout"`) {
			t.Error("导航链接应带 /admin 前缀")
		}
		// 未加前缀的链接会指向站点根，必须不存在
		if strings.Contains(body, `href="/logout"`) {
			t.Error("不应出现未加前缀的链接")
		}
	})
}
