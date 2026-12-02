package website

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"orderDishBot/internal/config"
)

func testServer() *Server {
	return &Server{
		cfg:         &config.Config{Env: "local", Admin: config.Admin{BaseURL: "https://example.com"}},
		botUsername: "pingefan_bot",
	}
}

// /api/meta must expose the widget bits and no secrets.
func TestHandleMeta(t *testing.T) {
	s := testServer()
	req := httptest.NewRequest(http.MethodGet, "/api/meta", nil)
	rec := httptest.NewRecorder()

	s.handleMeta(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "pingefan_bot") {
		t.Errorf("应包含 bot_username，实际 %s", body)
	}
	if !strings.Contains(body, "https://example.com/api/auth/telegram") {
		t.Errorf("应包含 auth_url，实际 %s", body)
	}
}

func TestCheckCSRF(t *testing.T) {
	s := testServer()

	// 缺失令牌 -> 拒绝
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	rec := httptest.NewRecorder()
	if s.checkCSRF(rec, req) {
		t.Error("缺少 CSRF 令牌时不应通过")
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("应 403，实际 %d", rec.Code)
	}

	// 头 != cookie -> 拒绝
	req = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: csrfCookie, Value: "abc"})
	req.Header.Set("X-CSRF-Token", "xyz")
	rec = httptest.NewRecorder()
	if s.checkCSRF(rec, req) {
		t.Error("令牌不匹配时不应通过")
	}

	// 一致 -> 通过
	req = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: csrfCookie, Value: "abc"})
	req.Header.Set("X-CSRF-Token", "abc")
	rec = httptest.NewRecorder()
	if !s.checkCSRF(rec, req) {
		t.Error("令牌一致时应通过")
	}
}
