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

	"orderDishBot/internal/model"
)

// mkTopup 建一个成员并提交一笔待确认充值
func mkTopup(t *testing.T, f *leaderFixture, amount string) (int64, int64) {
	t.Helper()
	member, err := f.db.GetOrCreateUser(uniqID(), "充值成员")
	if err != nil {
		t.Fatal(err)
	}
	wallet, err := f.db.GetOrCreateWallet(f.leaderID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.db.CreateTopupRequest(wallet.ID, model.PayGcash,
		decimal.RequireFromString(amount), "file_x", "测试", member.ID)
	if err != nil {
		t.Fatal(err)
	}
	return id, wallet.ID
}

func TestLeaderTopupsPageListsPending(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	mkTopup(t, f, "500.00")

	req := httptest.NewRequest("GET", "/adm/leader/topups", nil)
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("充值页应 200，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "500.00") {
		t.Error("应列出待确认金额")
	}
	if !strings.Contains(body, "充值成员") {
		t.Error("应显示成员名")
	}
	// 截图在 Telegram，页面必须提示去核对
	if !strings.Contains(body, "/topups") {
		t.Error("应提示在 Telegram 核对截图")
	}
}

func TestLeaderConfirmTopupCreditsBalance(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	id, walletID := mkTopup(t, f, "500.00")

	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	req := httptest.NewRequest("POST", "/adm/leader/topups/confirm", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("确认后应 303，实际 %d", w.Code)
	}
	wallet, err := f.db.GetWalletByID(walletID)
	if err != nil {
		t.Fatal(err)
	}
	if got := wallet.Balance.StringFixed(2); got != "500.00" {
		t.Errorf("余额应为 500.00，实际 %s", got)
	}

	// 必须留下流水
	txs, err := f.db.ListTransactionsByWallet(walletID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(txs) != 1 {
		t.Fatalf("应有 1 条流水，实际 %d", len(txs))
	}
	if txs[0].Type != model.TxTopup {
		t.Errorf("流水类型应为 topup，实际 %s", txs[0].Type)
	}
}

// 重复确认不得重复加钱
func TestLeaderConfirmTopupIsIdempotent(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	id, walletID := mkTopup(t, f, "300.00")

	post := func() {
		form := url.Values{"id": {strconv.FormatInt(id, 10)}}
		req := httptest.NewRequest("POST", "/adm/leader/topups/confirm", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(ck)
		f.srv.Routes().ServeHTTP(httptest.NewRecorder(), req)
	}
	post()
	post()

	wallet, _ := f.db.GetWalletByID(walletID)
	if got := wallet.Balance.StringFixed(2); got != "300.00" {
		t.Errorf("重复确认不应重复入账，余额应为 300.00，实际 %s", got)
	}
}

func TestLeaderRejectTopup(t *testing.T) {
	f := setupLeader(t, time.Hour)
	ck := f.enter(t)
	id, walletID := mkTopup(t, f, "200.00")

	form := url.Values{"id": {strconv.FormatInt(id, 10)}, "reason": {"金额不符"}}
	req := httptest.NewRequest("POST", "/adm/leader/topups/reject", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("退回后应 303，实际 %d", w.Code)
	}
	topup, err := f.db.GetTopupRequest(id)
	if err != nil {
		t.Fatal(err)
	}
	if topup.Status != model.TopupRejected {
		t.Errorf("状态应为 rejected，实际 %s", topup.Status)
	}
	if topup.RejectReason != "金额不符" {
		t.Errorf("应记录退回原因，实际 %q", topup.RejectReason)
	}
	// 退回不应动余额
	wallet, _ := f.db.GetWalletByID(walletID)
	if !wallet.Balance.IsZero() {
		t.Errorf("退回不应改变余额，实际 %s", wallet.Balance)
	}
}

// 团主不能处理别人名下的充值
func TestLeaderCannotConfirmOthersTopup(t *testing.T) {
	f := setupLeader(t, time.Hour)
	other := setupLeader(t, time.Hour)
	ck := f.enter(t)

	id, walletID := mkTopup(t, other, "999.00") // 属于另一位团主

	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	req := httptest.NewRequest("POST", "/adm/leader/topups/confirm", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(ck)
	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, req)

	wallet, _ := other.db.GetWalletByID(walletID)
	if !wallet.Balance.IsZero() {
		t.Errorf("不应能确认他人名下的充值，余额被改为 %s", wallet.Balance)
	}
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "error") {
		t.Errorf("应返回错误，实际跳转 %q", loc)
	}
}

func TestLeaderTopupsRequiresSession(t *testing.T) {
	f := setupLeader(t, time.Hour)

	w := httptest.NewRecorder()
	f.srv.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/adm/leader/topups", nil))
	if !strings.Contains(w.Body.String(), "会话已失效") {
		t.Error("无会话不应访问充值页")
	}
}
