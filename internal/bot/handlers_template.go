package bot

import (
	"database/sql"
	"fmt"
	"strings"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/model"
)

// template wizard steps
const (
	tplStepAddress = iota
	tplStepDeliveryTime
	tplStepContactName
	tplStepContactPhone
	tplStepContactTime
)

func (b *Bot) handleMyTemplate(c tele.Context) error {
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

	t, err := b.DB.GetLeaderTemplate(u.ID)
	if err != nil && err != sql.ErrNoRows {
		return c.Reply("查询失败：" + err.Error())
	}

	b.setSession(u.TelegramUserID, &session{Kind: sessTemplate, Step: tplStepAddress})

	var sb strings.Builder
	if err == sql.ErrNoRows {
		sb.WriteString("尚未设置默认送餐信息，现在开始设置。\n\n")
	} else {
		sb.WriteString("【当前默认送餐信息】\n")
		fmt.Fprintf(&sb, "送餐地址：%s\n送餐时间：%s\n联系人：%s\n联系电话：%s\n联系时间：%s\n\n重新设置：\n\n",
			dash(t.DeliveryAddress), dash(t.DeliveryTime), dash(t.ContactName), dash(t.ContactPhone), dash(t.ContactTime))
	}
	sb.WriteString("请输入【送餐地址】（发送 - 表示留空）")
	return c.Reply(sb.String())
}

// handleTemplateStep advances the delivery-template wizard. answer is the
// user's input, supplied either as a plain message or via /pick.
func (b *Bot) handleTemplateStep(c tele.Context, s *session, answer string) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	val := strings.TrimSpace(normalizeSpaces(answer))
	if val == "-" {
		val = ""
	}

	switch s.Step {
	case tplStepAddress:
		s.Data["address"] = val
		s.Step = tplStepDeliveryTime
		b.setSession(u.TelegramUserID, s)
		return c.Reply("请输入【送餐时间】，例如 12:00（发送 - 留空）")

	case tplStepDeliveryTime:
		s.Data["delivery_time"] = val
		s.Step = tplStepContactName
		b.setSession(u.TelegramUserID, s)
		return c.Reply("请输入【联系人姓名】（发送 - 留空）")

	case tplStepContactName:
		s.Data["contact_name"] = val
		s.Step = tplStepContactPhone
		b.setSession(u.TelegramUserID, s)
		return c.Reply("请输入【联系电话】（发送 - 留空）")

	case tplStepContactPhone:
		s.Data["contact_phone"] = val
		s.Step = tplStepContactTime
		b.setSession(u.TelegramUserID, s)
		return c.Reply("请输入【联系时间】，例如 11:00-12:00（发送 - 留空）")

	case tplStepContactTime:
		s.Data["contact_time"] = val
		b.clearSession(u.TelegramUserID)

		tpl := &model.LeaderTemplate{
			LeaderUserID:    u.ID,
			DeliveryAddress: s.Data["address"],
			DeliveryTime:    s.Data["delivery_time"],
			ContactName:     s.Data["contact_name"],
			ContactPhone:    s.Data["contact_phone"],
			ContactTime:     val,
		}
		if err := b.DB.SaveLeaderTemplate(tpl); err != nil {
			return c.Reply("保存失败：" + err.Error())
		}
		return c.Reply(fmt.Sprintf("✅ 默认送餐信息已保存：\n送餐地址：%s\n送餐时间：%s\n联系人：%s\n联系电话：%s\n联系时间：%s\n\n开桌时可直接沿用。",
			dash(tpl.DeliveryAddress), dash(tpl.DeliveryTime), dash(tpl.ContactName),
			dash(tpl.ContactPhone), dash(tpl.ContactTime)))
	}
	return nil
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
