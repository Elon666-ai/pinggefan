package admin

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLiveServerOverTCP boots the console on a real TCP listener and drives it
// with a real HTTP client, covering what the in-process httptest.Request cases
// cannot: actual socket serving, redirect behaviour and cookie round-tripping.
func TestLiveServerOverTCP(t *testing.T) {
	srvImpl, db := newTestServer(t, nil)

	ts := httptest.NewServer(srvImpl.Routes())
	defer ts.Close()

	// admin id must be known before the server config is built, so rebuild the
	// server with this user as administrator
	tgID := uniqID()
	adminSrv, _ := newTestServer(t, []int64{tgID})
	adminTS := httptest.NewServer(adminSrv.Routes())
	defer adminTS.Close()

	if _, err := db.GetOrCreateUser(tgID, "在线管理员"); err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}

	t.Run("登录页可访问", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/login")
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("应返回 200，实际 %d", resp.StatusCode)
		}
		body := readAll(t, resp)
		if !strings.Contains(body, "telegram-widget.js") {
			t.Error("应包含 Telegram Login Widget")
		}
		if !strings.Contains(body, "TG团餐网") {
			t.Error("应渲染站点标题")
		}
	})

	t.Run("未登录跳转", func(t *testing.T) {
		// don't follow redirects so we can assert on the 303 itself
		client := &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Get(ts.URL + "/")
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("应 303 跳转，实际 %d", resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "/login" {
			t.Errorf("应跳转 /login，实际 %q", loc)
		}
	})

	t.Run("完整登录流程", func(t *testing.T) {
		jar := newJar()
		client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

		payload := signFixtureWith(httpTestToken, map[string]string{
			"id":         strconv.FormatInt(tgID, 10),
			"first_name": "在线管理员",
			"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
		})
		q := url.Values{}
		for k, v := range payload {
			q.Set(k, v)
		}

		// login, following the redirect to the dashboard
		resp, err := client.Get(adminTS.URL + "/auth/telegram?" + q.Encode())
		if err != nil {
			t.Fatalf("登录请求失败: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("登录后应到达首页 200，实际 %d", resp.StatusCode)
		}
		if body := readAll(t, resp); !strings.Contains(body, "在线管理员") {
			t.Error("首页应显示登录用户名")
		}

		// session cookie should now unlock admin-only pages
		resp2, err := client.Get(adminTS.URL + "/restaurants")
		if err != nil {
			t.Fatalf("请求餐馆管理失败: %v", err)
		}
		defer resp2.Body.Close()

		if resp2.StatusCode != http.StatusOK {
			t.Fatalf("管理员应可访问餐馆管理，实际 %d", resp2.StatusCode)
		}

		// create a restaurant through the real form endpoint
		name := "在线建店" + strconv.FormatInt(tgID, 10)
		resp3, err := client.PostForm(adminTS.URL+"/restaurants/create",
			url.Values{"name": {name}})
		if err != nil {
			t.Fatalf("创建餐馆失败: %v", err)
		}
		defer resp3.Body.Close()

		if resp3.StatusCode != http.StatusOK {
			t.Fatalf("创建后应重定向回列表页，实际 %d", resp3.StatusCode)
		}
		if body := readAll(t, resp3); !strings.Contains(body, name) {
			t.Error("新建餐馆应出现在列表中")
		}
	})

	t.Run("404未知路径", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/no-such-page")
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("未知路径应 404，实际 %d", resp.StatusCode)
		}
	})
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return sb.String()
}

// newJar returns a cookie jar that keeps cookies across requests to the test server.
func newJar() http.CookieJar {
	j, _ := cookiejar.New(nil)
	return j
}
