package bot

import (
	"fmt"
	"strings"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/model"
)

// handleSetAccount records where members should send money for a method.
// Gcash QR codes can only be uploaded from the leader console, so this command
// covers the text fields and points at the console for the image.
//
//	/setaccount gcash 09171234567 | 张三
//	/setaccount cash 面交团主 | 工作日午休
func (b *Bot) handleSetAccount(c tele.Context) error {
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

	raw := payloadOf(c)
	if raw == "" {
		return c.Reply(accountUsage())
	}
	fields := strings.SplitN(raw, " ", 2)
	if len(fields) < 2 {
		return c.Reply(accountUsage())
	}
	method := model.PayMethod(strings.ToLower(strings.TrimSpace(fields[0])))
	if !model.IsActivePayMethod(method) {
		return c.Reply("方式仅支持：gcash / cash\n\n" + accountUsage())
	}

	// 第二段用 | 分隔账号与附加信息
	parts := strings.Split(strings.ReplaceAll(fields[1], "｜", "|"), "|")
	account := strings.TrimSpace(parts[0])
	if account == "" {
		return c.Reply("账号不能为空。\n\n" + accountUsage())
	}
	extra := ""
	if len(parts) >= 2 {
		extra = strings.TrimSpace(parts[1])
	}

	a := &model.PaymentAccount{
		LeaderUserID: u.ID,
		Method:       method,
		Account:      account,
	}
	// 保留已上传的收款码，避免命令改号码时把图冲掉
	if old, err := b.DB.GetPaymentAccount(u.ID, method); err == nil {
		a.QRPath = old.QRPath
	}
	if method == model.PayGcash {
		a.AccountName = extra
	} else {
		a.Note = extra
	}

	if err := b.DB.UpsertPaymentAccount(a); err != nil {
		return c.Reply("保存失败：" + err.Error())
	}
	msg := fmt.Sprintf("✅ 已设置 %s 收款方式：\n\n%s\n\n成员 /topup 时会看到此信息。",
		domain.PayMethodLabel(method), a.Display())
	if method == model.PayGcash && a.QRPath == "" {
		msg += "\n\n上传收款码请用团主后台：/leaderpanel"
	}
	return c.Reply(msg)
}

func accountUsage() string {
	return strings.Join([]string{
		"用法：/setaccount 方式 账号 | 附加信息",
		"",
		"Gcash（附加信息填户名）：",
		"  /setaccount gcash 09171234567 | 张三",
		"",
		"现金（附加信息填说明，可省略）：",
		"  /setaccount cash 面交团主 | 工作日午休时段",
		"",
		"上传 Gcash 收款码请用团主后台：/leaderpanel",
		"查看已设置：/myaccounts",
	}, "\n")
}

func (b *Bot) handleMyAccounts(c tele.Context) error {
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

	accounts, err := b.DB.ListPaymentAccounts(u.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(accounts) == 0 {
		return c.Reply("您还没有设置收款方式。\n成员充值时将不知道往哪转账。\n\n" + accountUsage())
	}

	var sb strings.Builder
	sb.WriteString("【我的收款方式】\n")
	for _, a := range accounts {
		if !model.IsActivePayMethod(a.Method) {
			continue // 已停用的历史方式不再展示
		}
		fmt.Fprintf(&sb, "\n%s\n%s\n", domain.PayMethodLabel(a.Method), a.Display())
	}
	sb.WriteString("\n修改：/setaccount 方式 账号 | 附加信息")
	sb.WriteString("\n收款码与更多设置：/leaderpanel")
	return c.Reply(sb.String())
}

func (b *Bot) handleDelAccount(c tele.Context) error {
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
	method := model.PayMethod(strings.ToLower(payloadOf(c)))
	if !model.IsActivePayMethod(method) {
		return c.Reply("用法：/delaccount 方式\n例如：/delaccount gcash")
	}
	if err := b.DB.DeletePaymentAccount(u.ID, method); err != nil {
		return c.Reply("删除失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("已删除 %s 收款方式。", domain.PayMethodLabel(method)))
}
