package admin

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

const leaderSessionCookie = "pgf_leader"

// leaderRoutes registers the leader console. It is deliberately separate from
// the platform admin pages: a leader link exposes only that leader's own
// wallets, tables and receivables — never platform-wide data.
func (s *Server) leaderRoutes(mux *http.ServeMux) {
	mux.HandleFunc(s.path("/leader/"), s.handleLeaderEntry)
	mux.HandleFunc(s.path("/leader/home"), s.handleLeaderHome)
	mux.HandleFunc(s.path("/leader/accounts"), s.handleLeaderAccounts)
	mux.HandleFunc(s.path("/leader/accounts/save"), s.handleLeaderSaveAccount)
	mux.HandleFunc(s.path("/leader/accounts/delete"), s.handleLeaderDeleteAccount)
	mux.HandleFunc(s.path("/leader/qr/"), s.handleQRImage)
	mux.HandleFunc(s.path("/leader/topups"), s.handleLeaderTopups)
	mux.HandleFunc(s.path("/leader/topups/confirm"), s.handleLeaderConfirmTopup)
	mux.HandleFunc(s.path("/leader/topups/reject"), s.handleLeaderRejectTopup)
	mux.HandleFunc(s.path("/leader/tables"), s.handleLeaderTables)
	mux.HandleFunc(s.path("/leader/tables/cancel"), s.handleLeaderCancelTable)
	mux.HandleFunc(s.path("/leader/tables/reopen"), s.handleLeaderReopenTable)
	mux.HandleFunc(s.path("/leader/tables/stop"), s.handleLeaderStopTable)
	mux.HandleFunc(s.path("/leader/bills"), s.handleLeaderBills)
	mux.HandleFunc(s.path("/leader/logout"), s.handleLeaderLogout)
}

type leaderPage struct {
	Title      string
	Base       string
	LeaderName string
	ExpiresAt  string
	Notice     string
	Error      string
	Active     string // 当前导航项
	Data       interface{}
}

func (s *Server) renderLeader(w http.ResponseWriter, name string, d leaderPage) {
	d.Base = s.basePath
	if err := s.tmpl.ExecuteTemplate(w, name, d); err != nil {
		logx.Error("团主页渲染失败", "template", name, "err", err.Error())
		http.Error(w, "渲染失败", http.StatusInternalServerError)
	}
}

// currentLeader resolves the leader behind the session cookie.
func (s *Server) currentLeader(r *http.Request) (*model.StoreAccessToken, *model.User, bool) {
	ck, err := r.Cookie(leaderSessionCookie)
	if err != nil {
		return nil, nil, false
	}
	id, ok := s.parseStoreSession(ck.Value)
	if !ok {
		return nil, nil, false
	}
	tok, err := s.db.GetStoreAccessTokenByID(id)
	if err != nil || tok.Scope != model.ScopeLeader {
		return nil, nil, false
	}
	u, err := s.db.GetUser(tok.LeaderUserID)
	if err != nil {
		return nil, nil, false
	}
	return tok, u, true
}

func (s *Server) handleLeaderEntry(w http.ResponseWriter, r *http.Request) {
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, s.path("/leader/")), "/")
	if token == "" || strings.Contains(token, "/") {
		http.NotFound(w, r)
		return
	}

	tok, err := s.db.GetStoreAccessToken(token)
	if err != nil || tok.Scope != model.ScopeLeader {
		s.renderLeader(w, "leader_invalid.html", leaderPage{
			Title: "链接无效", Error: "链接无效或已过期，请重新生成。",
		})
		return
	}
	if usable, reason := tok.Usable(time.Now()); !usable {
		s.renderLeader(w, "leader_invalid.html", leaderPage{Title: "链接不可用", Error: reason})
		return
	}

	if err := s.db.MarkTokenUsed(tok.ID); err != nil {
		logx.Warn("更新令牌使用记录失败", "token_id", tok.ID, "err", err.Error())
	}
	exp := time.Now().Add(storeSessionTTL)
	if exp.After(tok.ExpiresAt) {
		exp = tok.ExpiresAt
	}
	http.SetCookie(w, &http.Cookie{
		Name:     leaderSessionCookie,
		Value:    s.signStoreSession(tok.ID, tok.Token, exp.Unix()),
		Path:     s.path("/leader"),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
	})
	logx.Info("团主后台进入", "token_id", tok.ID, "leader_id", tok.LeaderUserID, "ip", clientIP(r))
	http.Redirect(w, r, s.path("/leader/home"), http.StatusSeeOther)
}

func (s *Server) handleLeaderLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: leaderSessionCookie, Value: "", Path: s.path("/leader"), MaxAge: -1,
	})
	http.Redirect(w, r, s.path("/leader/home"), http.StatusSeeOther)
}

// requireLeaderSession guards every leader page.
func (s *Server) requireLeaderSession(w http.ResponseWriter, r *http.Request) (*model.StoreAccessToken, *model.User, bool) {
	tok, u, ok := s.currentLeader(r)
	if !ok {
		s.renderLeader(w, "leader_invalid.html", leaderPage{
			Title: "请重新进入", Error: "会话已失效，请通过团主链接重新进入。",
		})
		return nil, nil, false
	}
	return tok, u, true
}

type leaderHomeData struct {
	Balance      string
	MemberCount  int
	Overdrawn    int
	OpenTables   int
	PendingTopup int
	UnpaidBills  int
	Accounts     int
}

func (s *Server) handleLeaderHome(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}

	d := leaderHomeData{}
	if wallets, err := s.db.ListWalletsByLeader(u.ID); err == nil {
		d.MemberCount = len(wallets)
		total := decimal.Zero
		for _, wl := range wallets {
			total = total.Add(wl.Balance)
			if wl.Balance.IsNegative() {
				d.Overdrawn++
			}
		}
		d.Balance = total.StringFixed(2)
	}
	if tables, err := s.db.ListTablesByLeader(u.ID, 200); err == nil {
		for _, t := range tables {
			if t.Status == model.TableOpen {
				d.OpenTables++
			}
		}
	}
	if tops, err := s.db.ListPendingTopupsByLeader(u.ID); err == nil {
		d.PendingTopup = len(tops)
	}
	if bills, err := s.db.ListBillsByLeader(u.ID, 500); err == nil {
		for _, b := range bills {
			if b.Status == model.BillUnpaid {
				d.UnpaidBills++
			}
		}
	}
	if accts, err := s.db.ListPaymentAccounts(u.ID); err == nil {
		d.Accounts = len(accts)
	}

	s.renderLeader(w, "leader_home.html", leaderPage{
		Title: "团主后台", LeaderName: u.DisplayName, Active: "home",
		ExpiresAt: tok.ExpiresAt.Format("2006-01-02 15:04"), Data: d,
	})
}

func (s *Server) handleLeaderAccounts(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	accounts, err := s.db.ListPaymentAccounts(u.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// 两种方式都列出来，未设置的显示空表单
	byMethod := map[model.PayMethod]*model.PaymentAccount{}
	for i := range accounts {
		byMethod[accounts[i].Method] = &accounts[i]
	}
	rows := make([]accountRow, 0, 2)
	for _, m := range model.ActivePayMethods() {
		row := accountRow{Method: string(m), Label: domain.PayMethodLabel(m)}
		if a, ok := byMethod[m]; ok {
			row.Account, row.AccountName, row.Note = a.Account, a.AccountName, a.Note
			row.QRPath = a.QRPath
			row.Configured = true
		}
		rows = append(rows, row)
	}

	s.renderLeader(w, "leader_accounts.html", leaderPage{
		Title: "收款方式", LeaderName: u.DisplayName, Active: "accounts",
		ExpiresAt: tok.ExpiresAt.Format("2006-01-02 15:04"),
		Notice:    r.URL.Query().Get("notice"),
		Error:     r.URL.Query().Get("error"),
		Data:      rows,
	})
}

type accountRow struct {
	Method      string
	Label       string
	Account     string
	AccountName string
	QRPath      string
	Note        string
	Configured  bool
}

func (s *Server) handleLeaderSaveAccount(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/accounts")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}

	// 收款码为图片上传，需按 multipart 解析
	if err := r.ParseMultipartForm(maxQRUploadBytes); err != nil && err != http.ErrNotMultipart {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("表单解析失败，图片可能过大"), http.StatusSeeOther)
		return
	}

	method := model.PayMethod(r.FormValue("method"))
	if !model.IsActivePayMethod(method) {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("方式无效"), http.StatusSeeOther)
		return
	}

	existing, _ := s.db.GetPaymentAccount(u.ID, method)
	a := &model.PaymentAccount{
		LeaderUserID: u.ID,
		Method:       method,
		Account:      strings.TrimSpace(r.FormValue("account")),
		AccountName:  strings.TrimSpace(r.FormValue("account_name")),
		Note:         strings.TrimSpace(r.FormValue("note")),
	}
	if existing != nil {
		a.QRPath = existing.QRPath // 未重新上传则沿用原图
	}

	if method == model.PayGcash {
		newPath, err := s.saveQRUpload(r, u.ID)
		if err != nil {
			http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		if newPath != "" {
			s.removeQRFile(a.QRPath) // 换图时清掉旧文件，避免堆积
			a.QRPath = newPath
		}
		if r.FormValue("remove_qr") == "1" {
			s.removeQRFile(a.QRPath)
			a.QRPath = ""
		}
		// 收款码与号码至少留一样，否则成员拿不到任何付款信息
		if a.QRPath == "" && a.Account == "" {
			http.Redirect(w, r, target+"?error="+url.QueryEscape("请上传收款码，或填写 Gcash 号码"),
				http.StatusSeeOther)
			return
		}
	} else if a.Account == "" {
		a.Account = "面交团主"
	}

	if err := s.db.UpsertPaymentAccount(a); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("保存失败："+err.Error()), http.StatusSeeOther)
		return
	}
	logx.Info("团主更新收款方式", "leader_id", u.ID, "method", string(method),
		"has_qr", a.QRPath != "")
	http.Redirect(w, r, target+"?notice="+url.QueryEscape("已保存 "+domain.PayMethodLabel(method)+" 收款方式"),
		http.StatusSeeOther)
}

const maxQRUploadBytes = 4 << 20 // 4MB，收款码截图远小于此

// saveQRUpload stores an uploaded QR image and returns its relative path.
// Returns "" when no new file was submitted.
func (s *Server) saveQRUpload(r *http.Request, leaderID int64) (string, error) {
	file, hdr, err := r.FormFile("qr")
	if err == http.ErrMissingFile || hdr == nil {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取上传文件失败")
	}
	defer file.Close()

	if hdr.Size > maxQRUploadBytes {
		return "", fmt.Errorf("图片过大，请压缩到 4MB 以内")
	}

	// 按内容而非文件名判断类型，避免伪造扩展名
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	head = head[:n]
	ext, ok := imageExt(http.DetectContentType(head))
	if !ok {
		return "", fmt.Errorf("仅支持 PNG / JPG 图片")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("读取上传文件失败")
	}

	if err := os.MkdirAll(s.uploadDir, 0o750); err != nil {
		return "", fmt.Errorf("创建上传目录失败")
	}
	name := fmt.Sprintf("qr_%d_%d%s", leaderID, time.Now().UnixNano(), ext)
	dst := filepath.Join(s.uploadDir, name)

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return "", fmt.Errorf("保存图片失败")
	}
	defer out.Close()

	if _, err := io.Copy(out, io.LimitReader(file, maxQRUploadBytes)); err != nil {
		return "", fmt.Errorf("写入图片失败")
	}
	return name, nil
}

func imageExt(contentType string) (string, bool) {
	switch contentType {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	default:
		return "", false
	}
}

// removeQRFile deletes a stored QR image, ignoring anything that looks like a
// path traversal attempt.
func (s *Server) removeQRFile(name string) {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return
	}
	_ = os.Remove(filepath.Join(s.uploadDir, name))
}

// handleQRImage serves an uploaded QR code. Only the owning leader may view it.
func (s *Server) handleQRImage(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.currentLeader(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, s.path("/leader/qr/"))
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	// 确认该图确属当前团主，避免凭文件名读取他人收款码
	owned := false
	if accounts, err := s.db.ListPaymentAccounts(u.ID); err == nil {
		for _, a := range accounts {
			if a.QRPath == name {
				owned = true
				break
			}
		}
	}
	if !owned {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(s.uploadDir, name))
}

func (s *Server) handleLeaderDeleteAccount(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/accounts")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	method := model.PayMethod(r.FormValue("method"))
	if err := s.db.DeletePaymentAccount(u.ID, method); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("删除失败"), http.StatusSeeOther)
		return
	}
	logx.Info("团主删除收款方式", "leader_id", u.ID, "method", string(method))
	http.Redirect(w, r, target+"?notice="+url.QueryEscape("已删除"), http.StatusSeeOther)
}

type topupRow struct {
	ID          int64
	MemberName  string
	MethodLabel string
	AmountStr   string
	Note        string
	SubmittedAt string
	Status      string
	StatusLabel string
	Pending     bool
	HasPhoto    bool
	RejectMsg   string
}

type leaderTopupsData struct {
	Pending      []topupRow
	History      []topupRow
	PendingTotal string
}

func (s *Server) handleLeaderTopups(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListTopupsByLeader(u.ID, 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	d := leaderTopupsData{}
	total := decimal.Zero
	for _, t := range list {
		row := topupRow{
			ID:          t.ID,
			MemberName:  t.MemberName,
			MethodLabel: domain.PayMethodLabel(t.Method),
			AmountStr:   t.Amount.StringFixed(2),
			Note:        t.Note,
			SubmittedAt: t.SubmittedAt.Format("2006-01-02 15:04"),
			Status:      string(t.Status),
			StatusLabel: topupStatusLabel(t.Status),
			Pending:     t.Status == model.TopupPending,
			HasPhoto:    t.PhotoFileID != "",
			RejectMsg:   t.RejectReason,
		}
		if row.Pending {
			d.Pending = append(d.Pending, row)
			total = total.Add(t.Amount)
		} else {
			d.History = append(d.History, row)
		}
	}
	d.PendingTotal = total.StringFixed(2)

	s.renderLeader(w, "leader_topups.html", leaderPage{
		Title: "充值入账", LeaderName: u.DisplayName, Active: "topups",
		ExpiresAt: tok.ExpiresAt.Format("2006-01-02 15:04"),
		Notice:    r.URL.Query().Get("notice"),
		Error:     r.URL.Query().Get("error"),
		Data:      d,
	})
}

func topupStatusLabel(s model.TopupStatus) string {
	switch s {
	case model.TopupPending:
		return "待确认"
	case model.TopupConfirmed:
		return "已入账"
	case model.TopupRejected:
		return "已退回"
	default:
		return string(s)
	}
}

func (s *Server) handleLeaderConfirmTopup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/topups")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("充值 ID 无效"), http.StatusSeeOther)
		return
	}

	// 走与 bot 相同的领域逻辑：校验归属、幂等、写流水
	topup, balance, err := s.svc.ConfirmTopup(id, u.ID)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	// 通知成员余额已变动
	if wallet, err := s.db.GetWalletByID(topup.WalletID); err == nil {
		if member, err := s.db.GetUser(wallet.MemberUserID); err == nil && member.TelegramChatID != 0 {
			s.notify(member.TelegramChatID, fmt.Sprintf("✅ 您的 %s 充值 %s 已入账，当前余额 %s。",
				domain.PayMethodLabel(topup.Method), topup.Amount.StringFixed(2), balance.StringFixed(2)))
		}
	}
	http.Redirect(w, r, target+"?notice="+
		url.QueryEscape(fmt.Sprintf("已入账 #%d，成员余额 %s", id, balance.StringFixed(2))),
		http.StatusSeeOther)
}

func (s *Server) handleLeaderRejectTopup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/topups")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("充值 ID 无效"), http.StatusSeeOther)
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if reason == "" {
		reason = "未说明"
	}

	topup, err := s.db.GetTopupRequest(id)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("充值记录不存在"), http.StatusSeeOther)
		return
	}
	wallet, err := s.db.GetWalletByID(topup.WalletID)
	if err != nil || wallet.LeaderUserID != u.ID {
		logx.Warn("尝试处理他人充值", "topup_id", id, "leader_id", u.ID)
		http.Redirect(w, r, target+"?error="+url.QueryEscape("无权处理该充值"), http.StatusSeeOther)
		return
	}
	if topup.Status != model.TopupPending {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("该充值已处理过"), http.StatusSeeOther)
		return
	}
	if err := s.db.RejectTopupRequest(id, u.ID, reason); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("操作失败"), http.StatusSeeOther)
		return
	}
	logx.Info("团主退回充值", "topup_id", id, "leader_id", u.ID, "reason", reason)

	if member, err := s.db.GetUser(wallet.MemberUserID); err == nil && member.TelegramChatID != 0 {
		s.notify(member.TelegramChatID, fmt.Sprintf("❌ 您的充值 #%d 被退回，原因：%s\n请核对后重新 /topup 提交。",
			id, reason))
	}
	http.Redirect(w, r, target+"?notice="+url.QueryEscape(fmt.Sprintf("已退回 #%d", id)),
		http.StatusSeeOther)
}

type leaderTableRow struct {
	model.DiningTable
	StatusLabel           string
	RestaurantName        string
	DeadlineStr           string
	Open                  bool
	Cancellable           bool   // 尚未终结（未取消），可从后台一键取消
	Reopenable            bool   // 已下单未结算，可重新接收点餐
	NewDeadlineInput      string // 重开表单里 datetime-local 输入框的默认值
	Remaining             int64  // 距门槛还差多少，已达标则 0
	People                int    // 参团人数
	AmountStr             string // 当前合计金额
	AcceptingSupplements  bool   // 是否仍处于补餐窗口
	SupplementDeadlineStr string // 补餐截止时间，仅补餐窗口内非空
	Items                 []repo.TableItemDetail
	Persons               []domain.PersonSummary
}

func (s *Server) handleLeaderTables(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	tables, err := s.db.ListTablesByLeader(u.ID, 50)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// 展开某一桌的点餐明细
	detailID := int64(0)
	if v := r.URL.Query().Get("table"); v != "" {
		detailID, _ = strconv.ParseInt(v, 10, 64)
	}

	rows := make([]leaderTableRow, 0, len(tables))
	for _, t := range tables {
		row := leaderTableRow{
			DiningTable: t,
			StatusLabel: domain.StatusLabel(t.Status),
			DeadlineStr: t.Deadline.Format("2006-01-02 15:04"),
			Open:        t.Status == model.TableOpen,
			// Keep the button aligned with Service.CancelTable. Failed rounds
			// and the transient organizer_paid state need a different recovery
			// path and must not advertise an action that will be rejected.
			Cancellable: t.Status == model.TableOpen ||
				t.Status == model.TableSucceeded ||
				t.Status == model.TableOrderSent ||
				t.Status == model.TableSupplement ||
				t.Status == model.TableServing ||
				t.Status == model.TableSettled,
			// 已下单未出餐：店主还没开始备餐，团主可重新开放点餐（改单/加单）
			Reopenable: t.Status == model.TableOrderSent ||
				t.Status == model.TableSupplement,
			NewDeadlineInput: time.Now().Add(2 * time.Hour).Format("2006-01-02T15:04"),
		}
		if rst, err := s.db.GetRestaurant(t.RestaurantID); err == nil {
			row.RestaurantName = rst.Name
		}
		if t.AcceptingSupplements(time.Now()) {
			row.AcceptingSupplements = true
			row.SupplementDeadlineStr = t.SupplementDeadline.Format("01-02 15:04")
		}

		// 份数与金额一律按实时点单聚合，而不是 t.TotalQuantity 这个成团时刻
		// 写入就不再更新的快照字段——否则发单后的补餐永远不计入历史列表的
		// 汇总栏（即便展开明细能看到，列表本身的数字也是旧的）。
		if items, err := s.db.ListTableItems(t.ID); err == nil {
			_, persons, total, qty := domain.BuildSummary(items)
			row.People = len(persons)
			row.AmountStr = total.StringFixed(2)
			row.TotalQuantity = qty
			if r := t.MinQuantity - qty; r > 0 {
				row.Remaining = r
			}
			// 明细表格（按人/按菜）只在进行中或被明点展开时才渲染，避免历史
			// 列表一次性把所有桌子的明细都撑开
			if row.Open || t.ID == detailID {
				row.Items = items
				row.Persons = persons
			}
		}
		rows = append(rows, row)
	}

	s.renderLeader(w, "leader_tables.html", leaderPage{
		Title: "点餐记录", LeaderName: u.DisplayName, Active: "tables",
		ExpiresAt: tok.ExpiresAt.Format("2006-01-02 15:04"), Data: rows,
	})
}

type leaderBillRow struct {
	repo.BillDetail
	StatusLabel string
	AmountStr   string
	CreatedStr  string
}

// handleLeaderCancelTable lets a leader end a round from the console instead
// of going into the group to type /canceltable. Covers the gap that command
// leaves: it only ever worked on the group's currently open table, so a
// round that already succeeded, was sent to the shop, or was even paid for
// (shop never delivered, discovered afterwards) had no console path at all.
// Reuses the same Service.CancelTable the bot command calls, so refunding on
// an already-settled round happens identically either way.
func (s *Server) handleLeaderCancelTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/tables")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	tableID, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("餐桌 ID 无效"), http.StatusSeeOther)
		return
	}

	// 归属校验：token 只认团主本人开过的桌，不能借桌号操作别人的桌
	t, err := s.db.GetDiningTable(tableID)
	if err != nil || t.LeaderUserID != u.ID {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("找不到该餐桌或无权操作"), http.StatusSeeOther)
		return
	}

	res, err := s.svc.CancelTable(tableID, u.ID)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	// 群里补一条通知，跟 bot 命令的行为保持一致，避免"网页操作了但群里毫无痕迹"
	if chat, cerr := s.db.GetChatByID(t.ChatID); cerr == nil {
		s.notify(chat.TelegramChatID, fmt.Sprintf("餐桌「%s」已在团主后台被取消。", t.Name))
	}

	notice := fmt.Sprintf("餐桌「%s」已取消", res.Table.Name)
	if res.Refunded {
		notice += fmt.Sprintf("，已退回 %d 笔扣款", len(res.Refunds))
		for _, rf := range res.Refunds {
			member, merr := s.db.GetUser(rf.UserID)
			if merr != nil || member.TelegramChatID == 0 {
				continue
			}
			s.notify(member.TelegramChatID, fmt.Sprintf(
				"↩️ 您在餐桌「%s」的消费 %s 已退款，当前余额 %s。\n（该桌已被团主取消）",
				res.Table.Name, rf.Amount.StringFixed(2), rf.NewBalance.StringFixed(2)))
		}
	}
	http.Redirect(w, r, target+"?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}

// handleLeaderReopenTable lets a leader reopen an order_sent round from the
// console so members can keep ordering/changing dishes before the shop
// actually delivers. Reuses Service.ReopenTable, which preserves existing
// order lines — nobody has to reorder from scratch.
func (s *Server) handleLeaderReopenTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/tables")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	tableID, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("餐桌 ID 无效"), http.StatusSeeOther)
		return
	}

	// 归属校验：token 只认团主本人开过的桌，不能借桌号操作别人的桌
	t, err := s.db.GetDiningTable(tableID)
	if err != nil || t.LeaderUserID != u.ID {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("找不到该餐桌或无权操作"), http.StatusSeeOther)
		return
	}

	// 表单用 <input type="datetime-local">，格式固定为 2006-01-02T15:04
	deadline, err := time.ParseInLocation("2006-01-02T15:04", r.FormValue("deadline"), time.Local)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("截止时间格式错误"), http.StatusSeeOther)
		return
	}

	res, err := s.svc.ReopenTable(tableID, deadline, 0)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	// 群里补一条通知：桌子已在网页重开，之前发给店主的订单不会自动撤回
	if chat, cerr := s.db.GetChatByID(t.ChatID); cerr == nil {
		s.notify(chat.TelegramChatID, fmt.Sprintf(
			"🔄 团主已在后台重新打开「%s」，可继续点餐/改单，新截止时间 %s。\n"+
				"⚠️ 该桌订单已发给店主，重新结算后请务必联系店主：以新订单为准，忽略旧订单。",
			t.Name, deadline.Format("2006-01-02 15:04")))
	}

	http.Redirect(w, r, target+"?notice="+
		url.QueryEscape(fmt.Sprintf("餐桌「%s」已重新开放点餐，截止 %s", res.Table.Name,
			deadline.Format("2006-01-02 15:04"))),
		http.StatusSeeOther)
}

// handleLeaderStopTable lets a leader end an open round from the console —
// the web equivalent of /closetable — without needing to go into the group.
// A deliberate close always 成团下单 (via CloseTableManually), matching the bot
// command; the minimum quantity only flops a round in the automatic deadline
// sweep. An empty table (nobody ordered) is refused with an error.
func (s *Server) handleLeaderStopTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	target := s.path("/leader/tables")
	if r.Method != http.MethodPost {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	tableID, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("餐桌 ID 无效"), http.StatusSeeOther)
		return
	}

	t, err := s.db.GetDiningTable(tableID)
	if err != nil || t.LeaderUserID != u.ID {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("找不到该餐桌或无权操作"), http.StatusSeeOther)
		return
	}

	res, err := s.svc.CloseTableManually(t)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}

	// 主动停止点餐一律成团：把订单发给店主，行为与 /closetable 一致
	rst, rerr := s.db.GetRestaurant(t.RestaurantID)
	orderSent := false
	if rerr == nil {
		if owner, oerr := s.db.GetUser(rst.OwnerUserID); oerr == nil && owner.TelegramChatID != 0 {
			s.notify(owner.TelegramChatID, res.OrderText)
			orderSent = true
		}
	}
	if orderSent {
		if err := s.svc.MarkOrderSent(t.ID); err != nil {
			logx.Warn("停止点餐后标记已下单失败", "table_id", t.ID, "err", err.Error())
		}
	}
	if chat, cerr := s.db.GetChatByID(t.ChatID); cerr == nil {
		msg := fmt.Sprintf("✅ 团主已在后台提前截单并下单\n\n%s",
			domain.FormatTableSummary(t, res.Dishes, res.Persons, res.GrandTotal, res.TotalQty))
		if orderSent {
			msg += "\n\n✅ 订单已发送给店主，已按当前点单生成应收账单；团主代付后请到群里发送 /paid 自动扣款。"
			if fresh, ferr := s.db.GetDiningTable(t.ID); ferr == nil && fresh.SupplementDeadline != nil {
				msg += fmt.Sprintf("\n\n🍚 补餐窗口已开放，截止 %s 前仍可发送「编号 份数」加点单点菜品（盒饭除外）。",
					fresh.SupplementDeadline.Format("01-02 15:04"))
			}
		} else {
			msg += "\n\n⚠️ 店主未与机器人建立私聊，订单未能自动送达，请团主手动转发。"
		}
		s.notify(chat.TelegramChatID, msg)
	}

	http.Redirect(w, r, target+"?notice="+
		url.QueryEscape(fmt.Sprintf("「%s」已提前截单并下单，共 %d 份", t.Name, res.TotalQty)),
		http.StatusSeeOther)
}

func (s *Server) handleLeaderBills(w http.ResponseWriter, r *http.Request) {
	tok, u, ok := s.requireLeaderSession(w, r)
	if !ok {
		return
	}
	bills, err := s.db.ListBillsByLeader(u.ID, 200)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rows := make([]leaderBillRow, 0, len(bills))
	unpaid := decimal.Zero
	for _, b := range bills {
		rows = append(rows, leaderBillRow{
			BillDetail:  b,
			StatusLabel: domain.BillStatusLabel(b.Status),
			AmountStr:   b.Amount.StringFixed(2),
			CreatedStr:  b.CreatedAt.Format("2006-01-02 15:04"),
		})
		if b.Status == model.BillUnpaid {
			unpaid = unpaid.Add(b.Amount)
		}
	}

	wallets, _ := s.db.ListWalletsByLeader(u.ID)
	walletRows := make([]leaderWalletRow, 0, len(wallets))
	for _, wl := range wallets {
		walletRows = append(walletRows, leaderWalletRow{
			MemberName: wl.MemberName,
			Balance:    wl.Balance.StringFixed(2),
			Overdrawn:  wl.Balance.IsNegative(),
		})
	}

	s.renderLeader(w, "leader_bills.html", leaderPage{
		Title: "应收记录", LeaderName: u.DisplayName, Active: "bills",
		ExpiresAt: tok.ExpiresAt.Format("2006-01-02 15:04"),
		Data: leaderBillsData{
			Bills:       rows,
			Wallets:     walletRows,
			UnpaidTotal: unpaid.StringFixed(2),
		},
	})
}

type leaderWalletRow struct {
	MemberName string
	Balance    string
	Overdrawn  bool
}

type leaderBillsData struct {
	Bills       []leaderBillRow
	Wallets     []leaderWalletRow
	UnpaidTotal string
}
