package admin

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	wrapWidthRx  = regexp.MustCompile(`\.wrap\s*\{[^}]*max-width:\s*(\d+)px`)
	mainWidthRx  = regexp.MustCompile(`\bmain\s*\{[^}]*max-width:\s*(\d+)px`)
	wrapPadRx    = regexp.MustCompile(`\.wrap\s*\{[^}]*padding:\s*0\s+(\d+)px`)
	mainPadRx    = regexp.MustCompile(`\bmain\s*\{[^}]*padding:\s*0\s+(\d+)px`)
	cardPadRx    = regexp.MustCompile(`\.card\s*\{[^}]*padding:\s*(\d+)px`)
	headerBlockRx = regexp.MustCompile(`(?s)<header>.*?</header>`)
)

func mustInt(t *testing.T, m []string, what string) int {
	t.Helper()
	if m == nil {
		t.Fatalf("未能解析 %s", what)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("%s 解析失败: %v", what, err)
	}
	return n
}

// assertHeaderAlignsWithCardText verifies the header text starts at the same
// x-offset as text inside the cards. The header sits directly in .wrap, while
// card text is additionally indented by the card's own padding — so .wrap must
// carry main's padding plus the card padding.
func assertHeaderAlignsWithCardText(t *testing.T, body, label string) {
	t.Helper()

	header := headerBlockRx.FindString(body)
	if header == "" {
		t.Fatalf("%s：未找到 header 块", label)
	}
	if !strings.Contains(header, `class="wrap"`) {
		t.Errorf("%s：header 内部应包 .wrap 容器", label)
	}

	wrapW := mustInt(t, wrapWidthRx.FindStringSubmatch(body), label+" .wrap 宽度")
	mainW := mustInt(t, mainWidthRx.FindStringSubmatch(body), label+" main 宽度")
	if wrapW != mainW {
		t.Errorf("%s：.wrap 与 main 宽度应一致，实际 %d vs %d", label, wrapW, mainW)
	}

	wrapP := mustInt(t, wrapPadRx.FindStringSubmatch(body), label+" .wrap 内边距")
	mainP := mustInt(t, mainPadRx.FindStringSubmatch(body), label+" main 内边距")
	cardP := mustInt(t, cardPadRx.FindStringSubmatch(body), label+" .card 内边距")

	// 页头文字缩进 = wrapP；卡片内文字缩进 = mainP + cardP，两者必须相等
	if wrapP != mainP+cardP {
		t.Errorf("%s：页头文字与卡片内文字未对齐\n"+
			"  .wrap padding = %d\n  main padding + card padding = %d + %d = %d",
			label, wrapP, mainP, cardP, mainP+cardP)
	}
}

func TestAdminHeaderAlignsWithContent(t *testing.T) {
	tgID := uniqID()
	srv, db := newTestServer(t, []int64{tgID})
	if _, err := db.GetOrCreateUser(tgID, "对齐测试"); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	srv.Routes().ServeHTTP(w, authedRequest(srv, "GET", "/", tgID))
	if w.Code != http.StatusOK {
		t.Fatalf("首页应 200，实际 %d", w.Code)
	}
	assertHeaderAlignsWithCardText(t, w.Body.String(), "平台后台")
}

func TestLeaderHeaderAlignsWithContent(t *testing.T) {
	f := setupLeader(t, 3600000000000) // 1h
	ck := f.enter(t)

	req := httptest.NewRequest("GET", "/adm/leader/home", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("团主首页应 200，实际 %d", w.Code)
	}
	assertHeaderAlignsWithCardText(t, w.Body.String(), "团主后台")
}

// 导航胶囊自带内边距，需用负外边距抵消，否则导航文字比卡片内容右移
func TestLeaderNavCancelsPillPadding(t *testing.T) {
	f := setupLeader(t, 3600000000000)
	ck := f.enter(t)

	req := httptest.NewRequest("GET", "/adm/leader/home", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)
	body := w.Body.String()

	pillRx := regexp.MustCompile(`nav a\s*\{[^}]*padding:\s*\d+px\s+(\d+)px`)
	navMarginRx := regexp.MustCompile(`\bnav\s*\{[^}]*margin:[^;]*?-(\d+)px`)

	pill := mustInt(t, pillRx.FindStringSubmatch(body), "导航胶囊内边距")
	neg := mustInt(t, navMarginRx.FindStringSubmatch(body), "导航负外边距")

	if pill != neg {
		t.Errorf("导航负外边距应抵消胶囊内边距：padding=%dpx margin=-%dpx", pill, neg)
	}
}

func TestStoreHeaderAlignsWithContent(t *testing.T) {
	f := setupStore(t, 3600000000000)
	ck := f.enter(t)

	req := httptest.NewRequest("GET", "/admin/store/menu", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("店主菜单页应 200，实际 %d", w.Code)
	}
	assertHeaderAlignsWithCardText(t, w.Body.String(), "店主后台")
}
