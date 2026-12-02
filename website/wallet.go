package website

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/ocr"
)

const maxProofUploadBytes = 4 << 20 // 4MB

// handleMyWallets lists the member's balances across leaders.
func (s *Server) handleMyWallets(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	wallets, err := s.db.ListWalletsByMember(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(wallets))
	for _, wl := range wallets {
		out = append(out, map[string]any{
			"id": wl.ID, "leader_user_id": wl.LeaderUserID, "leader_name": wl.LeaderName,
			"balance": wl.Balance.StringFixed(2), "overdrawn": wl.Balance.IsNegative(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"wallets": out})
}

// handleMyBills lists the member's bills.
func (s *Server) handleMyBills(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	bills, err := s.db.ListBillsByUser(u.ID, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(bills))
	for _, b := range bills {
		out = append(out, map[string]any{
			"id": b.ID, "table_id": b.TableID, "table_name": b.TableName,
			"amount": b.Amount.StringFixed(2), "status": string(b.Status),
			"status_label": domain.BillStatusLabel(b.Status),
			"created_at":   b.CreatedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"bills": out})
}

// handleMyTransactions lists the member's wallet transactions.
func (s *Server) handleMyTransactions(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	txs, err := s.db.ListTransactionsByMember(u.ID, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(txs))
	for _, t := range txs {
		out = append(out, map[string]any{
			"id": t.ID, "type": string(t.Type), "type_label": domain.TxTypeLabel(t.Type),
			"amount": t.Amount.StringFixed(2), "balance_after": t.BalanceAfter.StringFixed(2),
			"leader_name": t.LeaderName, "note": t.Note,
			"created_at": t.CreatedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"transactions": out})
}

// handleMyTopups lists the member's own top-up requests.
func (s *Server) handleMyTopups(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListTopupsByMember(u.ID, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, map[string]any{
			"id": t.ID, "method": string(t.Method), "method_label": domain.PayMethodLabel(t.Method),
			"amount": t.Amount.StringFixed(2), "note": t.Note,
			"status": string(t.Status), "status_label": topupStatusLabel(t.Status),
			"reject_reason": t.RejectReason, "has_proof": t.ProofPath != "",
			"submitted_at": t.SubmittedAt.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"topups": out})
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

// handleSubmitTopup accepts a multipart top-up: leader, method, amount, note
// and an optional proof image (PNG/JPG).
func (s *Server) handleSubmitTopup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(maxProofUploadBytes); err != nil && err != http.ErrNotMultipart {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "表单解析失败，图片可能过大"})
		return
	}
	leaderID, err := strconv.ParseInt(r.FormValue("leader_user_id"), 10, 64)
	if err != nil || leaderID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择团主"})
		return
	}
	method := model.PayMethod(strings.ToLower(strings.TrimSpace(r.FormValue("method"))))
	if !model.IsActivePayMethod(method) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "付款方式仅支持 gcash / cash"})
		return
	}
	amount, err := decimal.NewFromString(strings.TrimSpace(r.FormValue("amount")))
	if err != nil || !amount.IsPositive() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "金额格式错误"})
		return
	}

	proofPath, perr := s.saveProofUpload(r, u.ID)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
		return
	}

	wallet, id, err := s.svc.SubmitTopupWeb(leaderID, u.ID, method, amount, proofPath, strings.TrimSpace(r.FormValue("note")))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ocrText, ocrAmount, ocrRef := s.recognizeTopupProof(proofPath)
	if ocrText != "" || ocrAmount != nil || ocrRef != "" {
		if err := s.db.UpdateTopupOCR(id, ocrText, ocrAmount, ocrRef); err != nil {
			logx.Warn("保存充值 OCR 失败", "topup_id", id, "err", err.Error())
		}
	}
	s.enqueueTopupRequest(wallet.LeaderUserID, id, u.DisplayName, method, amount, ocrAmount, ocrRef)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "topup_id": id, "wallet_id": wallet.ID,
		"amount": amount.StringFixed(2), "method_label": domain.PayMethodLabel(method),
	})
}

func (s *Server) enqueueTopupRequest(leaderUserID, topupID int64, memberName string,
	method model.PayMethod, amount decimal.Decimal, ocrAmount *decimal.Decimal, ocrRef string) {
	leader, err := s.db.GetUser(leaderUserID)
	if err != nil || leader.TelegramChatID == 0 {
		return
	}
	payload := fmt.Sprintf("💵 新充值待确认 #%d\n成员：%s\n方式：%s\n金额：%s",
		topupID, memberName, domain.PayMethodLabel(method), amount.StringFixed(2))
	if ocrAmount != nil {
		payload += "\nOCR 金额：" + ocrAmount.StringFixed(2)
		if !ocrAmount.Equal(amount) {
			payload += " ⚠️ 与申报金额不一致"
		}
	}
	if ocrRef != "" {
		payload += "\nOCR 参考号：" + ocrRef
	}
	payload += "\n\n请到后台确认入账"
	if _, err := s.db.Enqueue(&model.Notification{
		Channel: model.NotifyTelegramUser, TargetID: leader.TelegramChatID,
		Kind: "topup_request", RefType: "topup", RefID: topupID, Payload: payload,
	}); err != nil {
		logx.Warn("充值通知入队失败", "topup_id", topupID, "err", err.Error())
	}
}

// recognizeTopupProof runs best-effort OCR on a saved proof image. Missing
// tesseract or an unreadable file simply means no OCR hints.
func (s *Server) recognizeTopupProof(proofPath string) (string, *decimal.Decimal, string) {
	if strings.TrimSpace(proofPath) == "" {
		return "", nil, ""
	}
	full := filepath.Join(s.cfg.Admin.UploadDir, proofPath)
	res, err := ocr.Recognize(full)
	if err != nil {
		if !errors.Is(err, ocr.ErrUnavailable) {
			logx.Warn("充值凭证 OCR 失败", "path", proofPath, "err", err.Error())
		}
		return "", nil, ""
	}
	return res.Text, res.Amount, res.Reference
}

// saveProofUpload stores an uploaded top-up proof image.
func (s *Server) saveProofUpload(r *http.Request, userID int64) (string, error) {
	return s.saveImageUpload(r, "proof", "proof", userID)
}

// saveImageUpload stores an uploaded image (proof or payment QR) and returns
// its file name, or "" when no file was submitted. Validation mirrors the
// admin console: sniff the content type, cap the size, random file name.
func (s *Server) saveImageUpload(r *http.Request, field, prefix string, userID int64) (string, error) {
	file, hdr, err := r.FormFile(field)
	if err == http.ErrMissingFile || hdr == nil {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取上传文件失败")
	}
	defer file.Close()
	if hdr.Size > maxProofUploadBytes {
		return "", fmt.Errorf("图片过大，请压缩到 4MB 以内")
	}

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
	if err := os.MkdirAll(s.cfg.Admin.UploadDir, 0o750); err != nil {
		return "", fmt.Errorf("创建上传目录失败")
	}
	name := fmt.Sprintf("%s_%d_%d%s", prefix, userID, time.Now().UnixNano(), ext)
	out, err := os.OpenFile(filepath.Join(s.cfg.Admin.UploadDir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return "", fmt.Errorf("保存图片失败")
	}
	defer out.Close()
	if _, err := io.Copy(out, io.LimitReader(file, maxProofUploadBytes)); err != nil {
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

// safeUploadName rejects path traversal in stored file names.
func safeUploadName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..")
}

// handleTopupProof serves an uploaded proof image to its owner or the leader
// who must approve it.
func (s *Server) handleTopupProof(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "充值 ID 无效"})
		return
	}
	t, err := s.db.GetTopupRequest(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "充值记录不存在"})
		return
	}
	wallet, err := s.db.GetWalletByID(t.WalletID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "钱包不存在"})
		return
	}
	if wallet.MemberUserID != u.ID && wallet.LeaderUserID != u.ID && !s.cfg.IsAdmin(u.TelegramUserID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权查看"})
		return
	}
	if !safeUploadName(t.ProofPath) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "无凭证图片"})
		return
	}
	http.ServeFile(w, r, filepath.Join(s.cfg.Admin.UploadDir, t.ProofPath))
}

// handleMemberViewLeaderAccounts returns a leader's receiving accounts,
// including QR image URLs, so a member knows where to send money.
func (s *Server) handleMemberViewLeaderAccounts(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireSession(w, r); !ok {
		return
	}
	leaderID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团主 ID 无效"})
		return
	}
	accounts, err := s.db.ListPaymentAccounts(leaderID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(accounts))
	for _, a := range accounts {
		item := map[string]any{
			"method": string(a.Method), "label": domain.PayMethodLabel(a.Method),
			"account": a.Account, "account_name": a.AccountName, "note": a.Note,
		}
		if a.QRPath != "" {
			item["qr_url"] = fmt.Sprintf("/api/leaders/%d/qr/%s", leaderID, a.QRPath)
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// handleLeaderQR serves a leader's payment QR image to any logged-in user.
func (s *Server) handleLeaderQR(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireSession(w, r); !ok {
		return
	}
	leaderID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团主 ID 无效"})
		return
	}
	name := r.PathValue("name")
	if !safeUploadName(name) {
		http.NotFound(w, r)
		return
	}
	accounts, err := s.db.ListPaymentAccounts(leaderID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	for _, a := range accounts {
		if a.QRPath == name {
			http.ServeFile(w, r, filepath.Join(s.cfg.Admin.UploadDir, name))
			return
		}
	}
	http.NotFound(w, r)
}
