package website

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// requireTableLeader authorizes leader actions on a table: the opener or the
// group's current leader.
func (s *Server) requireTableLeader(w http.ResponseWriter, r *http.Request, t *model.DiningTable, userID int64) bool {
	if t.LeaderUserID == userID {
		return true
	}
	if chat, err := s.db.GetChatByID(t.ChatID); err == nil && chat.LeaderUserID == userID {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "只有团主可以执行此操作"})
	return false
}

func (s *Server) loadTableForAction(w http.ResponseWriter, r *http.Request) (*model.DiningTable, bool) {
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return nil, false
	}
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return nil, false
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return nil, false
	}
	if !s.requireTableLeader(w, r, t, u.ID) {
		return nil, false
	}
	return t, true
}

// handleExtendDeadline changes an open table's cutoff.
func (s *Server) handleExtendDeadline(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	var body struct {
		Deadline string `json:"deadline"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	deadline, err := parseWebDeadline(body.Deadline)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "截止时间格式错误"})
		return
	}
	fresh, err := s.svc.ExtendDeadline(t.ID, deadline)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "table": s.toTableView(fresh)})
}

// handleUpdateDelivery edits a round's delivery/contact info so the order copy
// sent to the shop (提前截单/下单) has the right address.
func (s *Server) handleUpdateDelivery(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	if t.Status == model.TableSettled || t.Status == model.TableCancelled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "已结算/已取消的餐桌不能修改送餐信息"})
		return
	}
	var body struct {
		DeliveryAddress string `json:"delivery_address"`
		DeliveryTime    string `json:"delivery_time"`
		ContactName     string `json:"contact_name"`
		ContactPhone    string `json:"contact_phone"`
		ContactTime     string `json:"contact_time"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if err := s.db.UpdateTableDelivery(t.ID,
		strings.TrimSpace(body.DeliveryAddress), strings.TrimSpace(body.DeliveryTime),
		strings.TrimSpace(body.ContactName), strings.TrimSpace(body.ContactPhone),
		strings.TrimSpace(body.ContactTime)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	logx.Info("更新送餐信息", "table_id", t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleReopenRound reopens a failed/succeeded/order_sent round, keeping orders.
func (s *Server) handleReopenRound(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	var body struct {
		Deadline    string `json:"deadline"`
		MinQuantity int64  `json:"min_quantity"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	deadline, err := parseWebDeadline(body.Deadline)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "截止时间格式错误"})
		return
	}
	res, err := s.svc.ReopenTable(t.ID, deadline, body.MinQuantity)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "table": s.toTableView(res.Table),
		"kept_qty": res.KeptQty, "people": res.People, "remaining": res.Remaining,
	})
}

// handleSettle marks the organizer as paid and settles bills, deducting
// wallets (overdraft allowed). Mirrors the bot's /paid.
func (s *Server) handleSettle(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	results, err := s.svc.PayAndSettle(t.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(results))
	for _, b := range results {
		out = append(out, map[string]any{
			"user_id": b.UserID, "display_name": b.DisplayName,
			"amount": b.Amount.StringFixed(2), "new_balance": b.NewBalance.StringFixed(2),
			"overdrawn": b.Overdrawn,
		})
		if b.Overdrawn {
			s.notifyMemberEvent(b.UserID, "bill_overdrawn", fmt.Sprintf(
				"您在餐桌「%s」消费 %s，当前余额 %s（已透支）。\n\n请及时充值。",
				t.Name, b.Amount.StringFixed(2), b.NewBalance.StringFixed(2)))
		}
	}
	s.notifySettledGroup(t, results)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bills": out})
}

// notifySettledGroup posts the settlement summary to the bound Telegram group,
// mirroring the bot's /paid message, so settling from the website is visible
// in the group instead of only nudging overdrawn members privately.
func (s *Server) notifySettledGroup(t *model.DiningTable, results []domain.BillResult) {
	if len(results) == 0 {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "💰 已代付并完成扣款\n\n餐桌：#%d %s\n\n", t.ID, t.Name)
	for _, b := range results {
		flag := ""
		if b.Overdrawn {
			flag = " ⚠️欠费"
		}
		fmt.Fprintf(&sb, "%s 扣 %s，余额 %s%s\n", b.DisplayName,
			b.Amount.StringFixed(2), b.NewBalance.StringFixed(2), flag)
	}
	s.notifyGroupEvent(t.ChatID, t.ID, "settle", sb.String())
}

// notifyRefundedGroup posts a refund summary to the bound Telegram group.
func (s *Server) notifyRefundedGroup(t *model.DiningTable, refunds []domain.RefundResult) {
	if len(refunds) == 0 {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "↩️ 已退款\n\n餐桌：#%d %s\n\n", t.ID, t.Name)
	for _, rf := range refunds {
		fmt.Fprintf(&sb, "%s 退 %s，余额 %s\n", rf.DisplayName,
			rf.Amount.StringFixed(2), rf.NewBalance.StringFixed(2))
	}
	s.notifyGroupEvent(t.ChatID, t.ID, "refund", sb.String())
}

// handleRefund reverses every paid bill on a settled round.
func (s *Server) handleRefund(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	_, u, _ := s.requireSession(w, r)
	refunds, err := s.svc.RefundTable(t.ID, u.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(refunds))
	for _, rf := range refunds {
		out = append(out, map[string]any{
			"user_id": rf.UserID, "display_name": rf.DisplayName,
			"amount": rf.Amount.StringFixed(2), "new_balance": rf.NewBalance.StringFixed(2),
		})
		s.notifyMemberEvent(rf.UserID, "refund", fmt.Sprintf(
			"↩️ 您在餐桌「%s」的消费 %s 已退款，当前余额 %s。",
			t.Name, rf.Amount.StringFixed(2), rf.NewBalance.StringFixed(2)))
	}
	s.notifyRefundedGroup(t, refunds)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refunds": out})
}

func (s *Server) notifyMember(userID int64, text string) {
	member, err := s.db.GetUser(userID)
	if err != nil || member.TelegramChatID == 0 {
		return
	}
	if _, err := s.db.Enqueue(&model.Notification{
		Channel: model.NotifyTelegramUser, TargetID: member.TelegramChatID,
		Kind: "member_notice", Payload: text,
	}); err != nil {
		logx.Warn("成员通知入队失败", "user_id", userID, "err", err.Error())
	}
}

// handleLeaderTopups lists pending + history top-ups for the leader.
func (s *Server) handleLeaderTopups(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListTopupsByLeader(u.ID, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	pending := []map[string]any{}
	history := []map[string]any{}
	total := decimal.Zero
	for _, t := range list {
		row := map[string]any{
			"id": t.ID, "member_name": t.MemberName, "method": string(t.Method),
			"method_label": domain.PayMethodLabel(t.Method), "amount": t.Amount.StringFixed(2),
			"note": t.Note, "status": string(t.Status), "status_label": topupStatusLabel(t.Status),
			"reject_reason": t.RejectReason, "source": t.Source,
			"has_proof":     t.ProofPath != "" || t.PhotoFileID != "",
			"submitted_at":  t.SubmittedAt.Format("2006-01-02 15:04"),
			"ocr_reference": t.OCRReference,
		}
		if t.OCRAmount != nil {
			row["ocr_amount"] = t.OCRAmount.StringFixed(2)
			row["ocr_mismatch"] = !t.OCRAmount.Equal(t.Amount)
		}
		if t.ProofPath != "" {
			row["proof_url"] = fmt.Sprintf("/api/topups/%d/proof", t.ID)
		}
		if t.Status == model.TopupPending {
			pending = append(pending, row)
			total = total.Add(t.Amount)
		} else {
			history = append(history, row)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pending": pending, "history": history, "pending_total": total.StringFixed(2),
	})
}

// handleLeaderConfirmTopup credits a member's wallet for a pending top-up.
func (s *Server) handleLeaderConfirmTopup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "充值 ID 无效"})
		return
	}
	topup, balance, err := s.svc.ConfirmTopup(id, u.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if wallet, werr := s.db.GetWalletByID(topup.WalletID); werr == nil {
		s.notifyMemberEvent(wallet.MemberUserID, "topup_confirmed",
			fmt.Sprintf("✅ 您的 %s 充值 %s 已入账，当前余额 %s。",
				domain.PayMethodLabel(topup.Method), topup.Amount.StringFixed(2), balance.StringFixed(2)))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "balance": balance.StringFixed(2)})
}

// handleLeaderRejectTopup returns a pending top-up to the member.
func (s *Server) handleLeaderRejectTopup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "充值 ID 无效"})
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decodeJSON(r, &body)
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "未说明"
	}
	topup, err := s.db.GetTopupRequest(id)
	if err != nil || topup.Status != model.TopupPending {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "该充值不存在或已处理"})
		return
	}
	wallet, err := s.db.GetWalletByID(topup.WalletID)
	if err != nil || wallet.LeaderUserID != u.ID {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权处理该充值"})
		return
	}
	if err := s.db.RejectTopupRequest(id, u.ID, reason); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "操作失败"})
		return
	}
	s.notifyMemberEvent(wallet.MemberUserID, "topup_rejected",
		fmt.Sprintf("❌ 您的充值 #%d 被退回，原因：%s", id, reason))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// leaderTableRow is a hosted table with live progress and collection status.
type leaderTableRow struct {
	tableView
	Quantity int64  `json:"quantity"`
	Amount   string `json:"amount"`
	Persons  int    `json:"persons"`
	Billed   string `json:"billed"`
	Paid     string `json:"paid"`
	Unpaid   string `json:"unpaid"`
}

// handleLeaderTables lists the tables the leader hosts, with per-table order
// progress and how much has been billed / collected.
func (s *Server) handleLeaderTables(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tables, err := s.db.ListTablesByLeader(u.ID, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]leaderTableRow, 0, len(tables))
	for i := range tables {
		t := &tables[i]
		row := leaderTableRow{tableView: s.toTableView(t)}
		if items, err := s.db.ListTableItems(t.ID); err == nil {
			_, persons, total, qty := domain.BuildSummary(items)
			row.Quantity = qty
			row.Amount = total.StringFixed(2)
			row.Persons = len(persons)
		}
		billed, paid, unpaid := decimal.Zero, decimal.Zero, decimal.Zero
		if bills, err := s.db.ListBillsByTable(t.ID); err == nil {
			for _, b := range bills {
				billed = billed.Add(b.Amount)
				switch b.Status {
				case model.BillPaid:
					paid = paid.Add(b.Amount)
				case model.BillUnpaid:
					unpaid = unpaid.Add(b.Amount)
				}
			}
		}
		row.Billed = billed.StringFixed(2)
		row.Paid = paid.StringFixed(2)
		row.Unpaid = unpaid.StringFixed(2)
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": out})
}

// handleLeaderJoinRequests lists pending join requests across the leader's groups.
func (s *Server) handleLeaderJoinRequests(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListPendingJoinRequestsByLeader(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, j := range list {
		out = append(out, map[string]any{
			"id": j.ID, "chat_id": j.ChatID, "chat_title": j.ChatTitle,
			"user_id": j.UserID, "user_name": j.RequesterName, "message": j.Message,
			"created_at": j.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": out})
}

// handleLeaderDecideJoin approves or rejects a pending join request.
func (s *Server) handleLeaderDecideJoin(w http.ResponseWriter, r *http.Request, approve bool) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "申请 ID 无效"})
		return
	}
	jr, err := s.db.GetJoinRequestByID(id)
	if err != nil || jr.Status != "pending" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "申请不存在或已处理"})
		return
	}
	chat, err := s.db.GetChatByID(jr.ChatID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "团不存在"})
		return
	}
	if chat.LeaderUserID != u.ID && !s.cfg.IsAdmin(u.TelegramUserID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权处理该申请"})
		return
	}
	changed, err := s.db.DecideJoinRequest(id, u.ID, approve)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "操作失败"})
		return
	}
	if !changed {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "申请已被处理"})
		return
	}
	if approve {
		if err := s.db.AddChatMember(jr.ChatID, jr.UserID, "member"); err != nil {
			logx.Warn("加入成员失败", "chat_id", jr.ChatID, "user_id", jr.UserID, "err", err.Error())
		}
		s.notifyMemberEvent(jr.UserID, "join_approved",
			fmt.Sprintf("✅ 团主已同意你加入「%s」，现在可以点餐了。", chat.Title))
	} else {
		s.notifyMemberEvent(jr.UserID, "join_rejected",
			fmt.Sprintf("❌ 你的加入申请「%s」被拒绝。", chat.Title))
	}
	logx.Info("加入申请处理", "request_id", id, "chat_id", jr.ChatID, "user_id", jr.UserID, "approve", approve)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLeaderJoinApprove(w http.ResponseWriter, r *http.Request) {
	s.handleLeaderDecideJoin(w, r, true)
}

func (s *Server) handleLeaderJoinReject(w http.ResponseWriter, r *http.Request) {
	s.handleLeaderDecideJoin(w, r, false)
}

// handleLeaderBills lists bills raised across the leader's tables.
func (s *Server) handleLeaderBills(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	bills, err := s.db.ListBillsByLeader(u.ID, 200)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(bills))
	unpaid := decimal.Zero
	for _, b := range bills {
		out = append(out, map[string]any{
			"id": b.ID, "table_id": b.TableID, "table_name": b.TableName,
			"display_name": b.DisplayName, "amount": b.Amount.StringFixed(2),
			"status": string(b.Status), "status_label": domain.BillStatusLabel(b.Status),
			"created_at": b.CreatedAt.Format("2006-01-02 15:04"),
		})
		if b.Status == model.BillUnpaid {
			unpaid = unpaid.Add(b.Amount)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"bills": out, "unpaid_total": unpaid.StringFixed(2)})
}

// handleLeaderMembers lists member balances under the leader.
func (s *Server) handleLeaderMembers(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	wallets, err := s.db.ListWalletsByLeader(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(wallets))
	total := decimal.Zero
	overdrawn := 0
	for _, wl := range wallets {
		out = append(out, map[string]any{
			"member_user_id": wl.MemberUserID, "member_name": wl.MemberName,
			"balance": wl.Balance.StringFixed(2), "overdrawn": wl.Balance.IsNegative(),
		})
		total = total.Add(wl.Balance)
		if wl.Balance.IsNegative() {
			overdrawn++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"members": out, "total_balance": total.StringFixed(2),
		"member_count": len(wallets), "overdrawn_count": overdrawn,
	})
}

// handleLeaderSendRedPacket manually credits a member's wallet under the
// leader. It is used for partial refunds and goodwill payments.
func (s *Server) handleLeaderSendRedPacket(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var body struct {
		MemberUserID int64  `json:"member_user_id"`
		Amount       string `json:"amount"`
		Note         string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	amount, err := decimal.NewFromString(strings.TrimSpace(body.Amount))
	if err != nil || !amount.IsPositive() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "红包金额必须大于 0"})
		return
	}
	res, err := s.svc.SendRedPacket(u.ID, body.MemberUserID, amount, strings.TrimSpace(body.Note))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	text := fmt.Sprintf("🧧 收到团主红包 %s", res.Amount.StringFixed(2))
	if res.Note != "" {
		text += "\n备注：" + res.Note
	}
	text += fmt.Sprintf("\n当前余额：%s", res.NewBalance.StringFixed(2))
	s.notifyMemberEvent(res.MemberUserID, "red_packet", text)
	logx.Info("网站团主发红包",
		"leader_id", u.ID, "member_id", res.MemberUserID,
		"amount", res.Amount.StringFixed(2), "balance", res.NewBalance.StringFixed(2))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "member_name": res.MemberName,
		"amount":      res.Amount.StringFixed(2),
		"new_balance": res.NewBalance.StringFixed(2),
		"note":        res.Note,
	})
}

// handleLeaderTransactions lists transactions across the leader's wallets.
func (s *Server) handleLeaderTransactions(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	txs, err := s.db.ListTransactionsByLeader(u.ID, 200)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(txs))
	for _, t := range txs {
		out = append(out, map[string]any{
			"id": t.ID, "type": string(t.Type), "type_label": domain.TxTypeLabel(t.Type),
			"amount": t.Amount.StringFixed(2), "balance_after": t.BalanceAfter.StringFixed(2),
			"member_name": t.MemberName, "note": t.Note,
			"created_at": t.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"transactions": out})
}

// handleLeaderAccounts lists the leader's own receiving accounts.
func (s *Server) handleLeaderAccounts(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	accounts, err := s.db.ListPaymentAccounts(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	byMethod := map[model.PayMethod]*model.PaymentAccount{}
	for i := range accounts {
		byMethod[accounts[i].Method] = &accounts[i]
	}
	out := make([]map[string]any, 0, len(model.ActivePayMethods()))
	for _, m := range model.ActivePayMethods() {
		row := map[string]any{"method": string(m), "label": domain.PayMethodLabel(m), "configured": false}
		if a, ok := byMethod[m]; ok {
			row["configured"] = true
			row["account"] = a.Account
			row["account_name"] = a.AccountName
			row["note"] = a.Note
			if a.QRPath != "" {
				row["qr_url"] = fmt.Sprintf("/api/leaders/%d/qr/%s", u.ID, a.QRPath)
			}
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// handleLeaderSaveAccount saves a receiving account (with optional QR upload).
func (s *Server) handleLeaderSaveAccount(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(maxProofUploadBytes); err != nil && err != http.ErrNotMultipart {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "表单解析失败，图片可能过大"})
		return
	}
	method := model.PayMethod(strings.ToLower(strings.TrimSpace(r.FormValue("method"))))
	if !model.IsActivePayMethod(method) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "方式无效"})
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
		a.QRPath = existing.QRPath
	}

	if method == model.PayGcash {
		newPath, err := s.saveImageUpload(r, "qr", "qr", u.ID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if newPath != "" {
			a.QRPath = newPath
		}
		if r.FormValue("remove_qr") == "1" {
			a.QRPath = ""
		}
		if a.QRPath == "" && a.Account == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请上传收款码，或填写 Gcash 号码"})
			return
		}
	} else if a.Account == "" {
		a.Account = "面交团主"
	}

	if err := s.db.UpsertPaymentAccount(a); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	logx.Info("团主更新收款方式", "leader_id", u.ID, "method", string(method), "has_qr", a.QRPath != "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleLeaderDeleteAccount removes a receiving account.
func (s *Server) handleLeaderDeleteAccount(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	method := model.PayMethod(strings.ToLower(r.PathValue("method")))
	if !model.IsActivePayMethod(method) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "方式无效"})
		return
	}
	if err := s.db.DeletePaymentAccount(u.ID, method); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "删除失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
