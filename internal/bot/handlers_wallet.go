package bot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/ocr"
	"orderDishBot/internal/repo"
)

// listMemberWallets fetches a member's wallets, falling back to
// reconcileWalletFromGroups when none are found. That fallback covers
// members who only ever contacted the bot in private — currentUser's
// group-side linking (ensureMemberWallet) never had a chance to run for
// them, so without this a member who private-messages /topup before ever
// speaking in the group sees "no leader linked" even though they belong to
// a group with a bound leader.
func (b *Bot) listMemberWallets(u *model.User) ([]repo.WalletDetail, error) {
	wallets, err := b.DB.ListWalletsByMember(u.ID)
	if err != nil || len(wallets) > 0 {
		return wallets, err
	}
	b.reconcileWalletFromGroups(u.ID, u.TelegramUserID)
	return b.DB.ListWalletsByMember(u.ID)
}

// handleTopupHint explains how to top up. The amount and method can't be
// carried on a button, so the button lands here rather than on handleTopup.
func (b *Bot) handleTopupHint(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	return c.Send("充值：/topup 方式 金额\n方式可选：gcash / cash\n例如：/topup gcash 500\n\n" +
		"先用 /payto 查看团主收款账号。")
}

func (b *Bot) handleTopup(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	fields := payloadFields(c)
	if len(fields) < 2 {
		return c.Reply("用法：/topup 方式 金额\n方式可选：gcash / cash\n例如：/topup gcash 500")
	}
	method := model.PayMethod(strings.ToLower(fields[0]))
	if !model.IsActivePayMethod(method) {
		return c.Reply("付款方式仅支持：gcash / cash")
	}
	amount, err := decimal.NewFromString(fields[1])
	if err != nil || !amount.IsPositive() {
		return c.Reply("金额格式错误，请输入正数。")
	}

	wallets, err := b.listMemberWallets(u)
	if err != nil {
		return c.Reply("查询钱包失败：" + err.Error())
	}
	if len(wallets) == 0 {
		return c.Reply("您还没有关联任何团主。请先在群里发一次消息，或参与一次点餐。")
	}

	var walletID int64
	if len(wallets) == 1 {
		walletID = wallets[0].ID
	} else {
		// multiple leaders: require explicit choice
		if len(fields) < 3 {
			var sb strings.Builder
			sb.WriteString("您关联了多位团主，请指定团主编号：\n")
			for i, w := range wallets {
				fmt.Fprintf(&sb, "%d. %s（余额 %s）\n", i+1, w.LeaderName, w.Balance.StringFixed(2))
			}
			fmt.Fprintf(&sb, "\n用法：/topup %s %s 团主编号\n例如：/topup %s %s 1", fields[0], fields[1], fields[0], fields[1])
			return c.Reply(sb.String())
		}
		idx, err := strconv.Atoi(fields[2])
		if err != nil || idx < 1 || idx > len(wallets) {
			return c.Reply("团主编号无效。")
		}
		walletID = wallets[idx-1].ID
	}

	wallet, err := b.DB.GetWalletByID(walletID)
	if err != nil {
		return c.Reply("查询钱包失败：" + err.Error())
	}

	if method == model.PayCash {
		id, err := b.DB.CreateTopupRequest(walletID, method, amount, "", "现金充值", u.ID)
		if err != nil {
			return c.Reply("提交失败：" + err.Error())
		}
		b.notifyLeaderOfTopup(walletID, id, u.DisplayName, method, amount, nil, "")
		msg := fmt.Sprintf("已提交现金充值申请 #%d（金额 %s），请等待团主确认入账。",
			id, amount.StringFixed(2))
		if info := b.receivingAccountInfo(wallet.LeaderUserID, method); info != "" {
			msg += "\n\n" + info
		}
		return c.Reply(msg)
	}

	// 转账前必须告知收款账号，否则成员无从付款
	acct, err := b.DB.GetPaymentAccount(wallet.LeaderUserID, method)
	if err != nil {
		return c.Reply(fmt.Sprintf(
			"团主尚未设置 %s 收款方式，请先联系团主设置。\n\n"+
				"也可用 /topup cash %s 走线下现金。",
			domain.PayMethodLabel(method), amount.StringFixed(2)))
	}

	b.setSession(u.TelegramUserID, &session{
		Kind:     sessTopupPhoto,
		WalletID: walletID,
		Data:     map[string]string{"method": string(method), "amount": amount.String()},
	})

	caption := fmt.Sprintf("【收款方式】\n%s\n\n请转账 %s 后，把转账截图发给我（可在图片说明中附加备注）。",
		acct.Display(), amount.StringFixed(2))

	// 有收款码就直接把图发过去，成员扫码即可付款
	if acct.QRPath != "" {
		if p := b.qrFilePath(acct.QRPath); p != "" {
			if err := c.Reply(&tele.Photo{File: tele.FromDisk(p), Caption: caption}); err == nil {
				return nil
			}
			logx.Warn("发送收款码失败，回退为文字", "leader_id", wallet.LeaderUserID)
		}
	}
	return c.Reply(caption)
}

// qrFilePath resolves a stored QR file name to an on-disk path, returning ""
// when the file is missing or the name looks unsafe.
func (b *Bot) qrFilePath(name string) string {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return ""
	}
	p := filepath.Join(b.Cfg.Admin.UploadDir, name)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// receivingAccountInfo renders the leader's account for a method, or "" when
// unset. Members need this before they can transfer anything.
func (b *Bot) receivingAccountInfo(leaderUserID int64, method model.PayMethod) string {
	a, err := b.DB.GetPaymentAccount(leaderUserID, method)
	if err != nil {
		return ""
	}
	return "【收款方式】\n" + a.Display()
}

func (b *Bot) handlePhoto(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return nil
	}
	s, ok := b.getSession(u.TelegramUserID)
	if !ok || s.Kind != sessTopupPhoto {
		return nil
	}
	photo := c.Message().Photo
	if photo == nil {
		return c.Reply("未检测到图片，请重新发送截图。")
	}

	amount, err := decimal.NewFromString(s.Data["amount"])
	if err != nil {
		b.clearSession(u.TelegramUserID)
		return c.Reply("内部错误：金额解析失败，请重新 /topup")
	}
	method := model.PayMethod(s.Data["method"])

	id, err := b.DB.CreateTopupRequest(s.WalletID, method, amount, photo.FileID, c.Message().Caption, u.ID)
	if err != nil {
		return c.Reply("提交失败：" + err.Error())
	}
	ocrText, ocrAmount, ocrRef := b.recognizeTopupPhoto(photo.FileID)
	if ocrText != "" || ocrAmount != nil || ocrRef != "" {
		if err := b.DB.UpdateTopupOCR(id, ocrText, ocrAmount, ocrRef); err != nil {
			logx.Warn("保存充值 OCR 失败", "topup_id", id, "err", err.Error())
		}
	}
	b.clearSession(u.TelegramUserID)
	b.notifyLeaderOfTopup(s.WalletID, id, u.DisplayName, method, amount, ocrAmount, ocrRef)

	return c.Reply(fmt.Sprintf("已提交 %s 充值凭证 #%d（金额 %s），请等待团主确认入账。",
		domain.PayMethodLabel(method), id, amount.StringFixed(2)))
}

// recognizeTopupPhoto downloads a Telegram proof photo and runs best-effort
// OCR on it. A missing tesseract or a failed download only means no OCR hints.
func (b *Bot) recognizeTopupPhoto(fileID string) (string, *decimal.Decimal, string) {
	file, err := b.TB.FileByID(fileID)
	if err != nil {
		logx.Warn("下载充值凭证失败", "err", err.Error())
		return "", nil, ""
	}
	tmp, err := os.CreateTemp("", "topup-ocr-*.jpg")
	if err != nil {
		return "", nil, ""
	}
	name := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(name)
	if err := b.TB.Download(&file, name); err != nil {
		logx.Warn("保存充值凭证失败", "err", err.Error())
		return "", nil, ""
	}
	res, err := ocr.Recognize(name)
	if err != nil {
		if !errors.Is(err, ocr.ErrUnavailable) {
			logx.Warn("充值凭证 OCR 失败", "err", err.Error())
		}
		return "", nil, ""
	}
	return res.Text, res.Amount, res.Reference
}

func (b *Bot) notifyLeaderOfTopup(walletID, topupID int64, memberName string,
	method model.PayMethod, amount decimal.Decimal, ocrAmount *decimal.Decimal, ocrRef string) {

	w, err := b.DB.GetWalletByID(walletID)
	if err != nil {
		return
	}
	leader, err := b.DB.GetUser(w.LeaderUserID)
	if err != nil || leader.TelegramChatID == 0 {
		return
	}
	msg := fmt.Sprintf("💵 新充值待确认 #%d\n成员：%s\n方式：%s\n金额：%s",
		topupID, memberName, domain.PayMethodLabel(method), amount.StringFixed(2))
	if ocrAmount != nil {
		msg += "\nOCR 金额：" + ocrAmount.StringFixed(2)
		if !ocrAmount.Equal(amount) {
			msg += " ⚠️ 与申报金额不一致"
		}
	}
	if ocrRef != "" {
		msg += "\nOCR 参考号：" + ocrRef
	}
	msg += "\n\n/topups 查看凭证并确认"
	b.notify(leader.TelegramChatID, msg)
}

func (b *Bot) handleTopups(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	if !b.requireLeader(c, u) {
		return nil
	}
	list, err := b.DB.ListPendingTopupsByLeader(u.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(list) == 0 {
		return c.Reply("暂无待确认的充值。")
	}
	for _, t := range list {
		caption := fmt.Sprintf("充值 #%d\n成员：%s\n方式：%s\n金额：%s\n备注：%s",
			t.ID, t.MemberName, domain.PayMethodLabel(t.Method), t.Amount.StringFixed(2), dash(t.Note))
		if t.OCRAmount != nil {
			caption += "\nOCR 金额：" + t.OCRAmount.StringFixed(2)
			if !t.OCRAmount.Equal(t.Amount) {
				caption += " ⚠️ 与申报金额不一致"
			}
		}
		if t.OCRReference != "" {
			caption += "\nOCR 参考号：" + t.OCRReference
		}
		caption += fmt.Sprintf("\n\n/confirmtopup %d\n/rejecttopup %d <原因>", t.ID, t.ID)
		if t.PhotoFileID != "" {
			_ = c.Send(&tele.Photo{File: tele.File{FileID: t.PhotoFileID}, Caption: caption})
		} else {
			_ = c.Send(caption)
		}
	}
	return nil
}

func (b *Bot) handleConfirmTopup(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	if !b.requireLeader(c, u) {
		return nil
	}
	id, err := strconv.ParseInt(payloadOf(c), 10, 64)
	if err != nil {
		return c.Reply("用法：/confirmtopup 充值ID\n例如：/confirmtopup 3\n\n用 /topups 查看待确认的充值及其 ID")
	}

	topup, newBalance, err := b.Svc.ConfirmTopup(id, u.ID)
	if err != nil {
		return c.Reply("确认失败：" + err.Error())
	}

	// tell the member their balance changed
	w, err := b.DB.GetWalletByID(topup.WalletID)
	if err == nil {
		if member, err := b.DB.GetUser(w.MemberUserID); err == nil && member.TelegramChatID != 0 {
			b.notify(member.TelegramChatID, fmt.Sprintf("✅ 您的 %s 充值 %s 已入账，当前余额 %s。",
				domain.PayMethodLabel(topup.Method), topup.Amount.StringFixed(2), newBalance.StringFixed(2)))
		}
	}
	return c.Reply(fmt.Sprintf("已确认充值 #%d，成员当前余额 %s。", id, newBalance.StringFixed(2)))
}

func (b *Bot) handleRejectTopup(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	if !b.requireLeader(c, u) {
		return nil
	}
	fields := payloadFields(c)
	if len(fields) < 1 {
		return c.Reply("用法：/rejecttopup 充值ID 原因\n例如：/rejecttopup 3 金额与截图不符")
	}
	id, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return c.Reply("充值ID格式错误。")
	}
	reason := "未说明"
	if len(fields) > 1 {
		reason = strings.Join(fields[1:], " ")
	}

	topup, err := b.DB.GetTopupRequest(id)
	if err != nil {
		return c.Reply("充值记录不存在。")
	}
	w, err := b.DB.GetWalletByID(topup.WalletID)
	if err != nil || w.LeaderUserID != u.ID {
		return c.Reply("无权处理该充值。")
	}
	if err := b.DB.RejectTopupRequest(id, u.ID, reason); err != nil {
		return c.Reply("操作失败：" + err.Error())
	}
	if member, err := b.DB.GetUser(w.MemberUserID); err == nil && member.TelegramChatID != 0 {
		b.notify(member.TelegramChatID, fmt.Sprintf("❌ 您的充值 #%d 被退回，原因：%s\n请核对后重新 /topup 提交。", id, reason))
	}
	return c.Reply(fmt.Sprintf("已退回充值 #%d，原因：%s", id, reason))
}

func (b *Bot) handleMyBalance(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	wallets, err := b.listMemberWallets(u)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(wallets) == 0 {
		return c.Reply("您还没有关联任何团主。请先在群里发一次消息，或参与一次点餐。")
	}
	var sb strings.Builder
	sb.WriteString("【我的余额】\n\n")
	for _, w := range wallets {
		flag := ""
		if w.Balance.IsNegative() {
			flag = " ⚠️欠费"
		}
		fmt.Fprintf(&sb, "团主 %s：%s%s\n", w.LeaderName, w.Balance.StringFixed(2), flag)
	}
	sb.WriteString("\n充值：/topup 方式 金额，例如 /topup gcash 500")
	sb.WriteString("\n查看团主收款账号：/payto")
	return c.Reply(sb.String())
}

// handlePayTo shows a member where to send money, before they commit to a
// top-up flow.
func (b *Bot) handlePayTo(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	wallets, err := b.listMemberWallets(u)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(wallets) == 0 {
		return c.Reply("您还没有关联任何团主。请先在群里发一次消息，或参与一次点餐。")
	}

	var sb strings.Builder
	for _, w := range wallets {
		accounts, err := b.DB.ListPaymentAccounts(w.LeaderUserID)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "【团主 %s】\n", w.LeaderName)
		if len(accounts) == 0 {
			sb.WriteString("尚未设置收款方式，请联系团主。\n\n")
			continue
		}
		for _, a := range accounts {
			fmt.Fprintf(&sb, "%s\n%s\n\n", domain.PayMethodLabel(a.Method), a.Display())
		}
	}
	sb.WriteString("转账后用 /topup 方式 金额 提交凭证。")
	return c.Reply(sb.String())
}

func (b *Bot) handleMyBills(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	bills, err := b.DB.ListBillsByUser(u.ID, 15)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(bills) == 0 {
		return c.Reply("暂无账单记录。")
	}
	var sb strings.Builder
	sb.WriteString("【我的账单】\n\n")
	for _, bl := range bills {
		fmt.Fprintf(&sb, "#%d %s\n  %s - %s\n", bl.ID, bl.TableName,
			bl.Amount.StringFixed(2), domain.BillStatusLabel(bl.Status))
	}
	return c.Reply(sb.String())
}

func (b *Bot) handleMyTx(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	txs, err := b.DB.ListTransactionsByMember(u.ID, 20)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(txs) == 0 {
		return c.Reply("暂无流水记录。")
	}
	var sb strings.Builder
	sb.WriteString("【我的流水】\n\n")
	for _, t := range txs {
		fmt.Fprintf(&sb, "%s %s %s → 余额 %s\n  %s\n",
			t.CreatedAt.Format("01-02 15:04"), domain.TxTypeLabel(t.Type),
			t.Amount.StringFixed(2), t.BalanceAfter.StringFixed(2), dash(t.Note))
	}
	return c.Reply(sb.String())
}

func (b *Bot) handleLedger(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	if !b.requireLeader(c, u) {
		return nil
	}
	wallets, err := b.DB.ListWalletsByLeader(u.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(wallets) == 0 {
		return c.Reply("您名下还没有成员。")
	}
	var sb strings.Builder
	sb.WriteString("【名下成员余额】\n\n")
	total := decimal.Zero
	for _, w := range wallets {
		flag := ""
		if w.Balance.IsNegative() {
			flag = " ⚠️欠费"
		}
		fmt.Fprintf(&sb, "%s：%s%s\n", w.MemberName, w.Balance.StringFixed(2), flag)
		total = total.Add(w.Balance)
	}
	fmt.Fprintf(&sb, "\n合计：%s", total.StringFixed(2))
	return c.Reply(sb.String())
}
