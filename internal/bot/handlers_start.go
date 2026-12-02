package bot

import (
	"fmt"
	"strings"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/model"
)

func (b *Bot) handleStart(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	payload := strings.TrimSpace(c.Message().Payload)
	if strings.HasPrefix(payload, "claim_") {
		return b.claimRestaurant(c, u, strings.TrimPrefix(payload, "claim_"))
	}

	// 群里点「私聊我查询」链接过来时，直接给出答案，省去再敲一次命令
	switch payload {
	case "balance":
		return b.handleMyBalance(c)
	case "bills":
		return b.handleMyBills(c)
	case "tx":
		return b.handleMyTx(c)
	case "payto":
		return b.handlePayTo(c)
	case "topup":
		return b.handleTopupHint(c)
	}

	text := strings.Join([]string{
		"欢迎使用「TG团餐网」🍚",
		"",
		"【点餐】在群里发送「编号 份数」，例如 1 2",
		"【充值】/topup gcash 500，先用 /payto 查收款账号",
		"",
		"下面的按钮可直接查询，也可输入 / 选择命令。",
		"",
		"想开团？发送 /becomeleader 成为团主。",
		"店主：认领餐馆后用 /menuhelp 管理菜单。",
	}, "\n")
	return c.Send(text, b.keyboardFor(c, u))
}

// handleHelp lists what the caller can actually do, tailored to their roles.
// Works in groups too — members ask "how do I check my balance?" there.
func (b *Bot) handleHelp(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	inGroup := c.Chat() != nil && c.Chat().Type != tele.ChatPrivate

	var sb strings.Builder
	sb.WriteString("【TG团餐网 · 常用命令】\n\n")

	sb.WriteString("点餐（群内）\n")
	sb.WriteString("  /menu        查看菜单\n")
	sb.WriteString("  1 2          点 1 号菜 2 份\n")
	sb.WriteString("  /status      本桌进度：谁点了什么、还差几份\n")
	sb.WriteString("  /mytable     我点了什么\n")
	sb.WriteString("  /cancel 1    取消某道菜\n\n")

	sb.WriteString("钱包（私聊）\n")
	if inGroup {
		// 群里给链接，点一下直达，省得再找 bot
		if l := b.privateLink("balance"); l != "" {
			sb.WriteString("  我的余额 → " + l + "\n")
		}
		if l := b.privateLink("payto"); l != "" {
			sb.WriteString("  收款账号 → " + l + "\n")
		}
		sb.WriteString("  另有 /mybills 账单、/mytx 流水、/topup 充值\n")
		sb.WriteString("  充值方式：gcash / cash，如 /topup gcash 500\n\n")
	} else {
		sb.WriteString("  /mybalance   我的余额\n")
		sb.WriteString("  /mybills     我的账单\n")
		sb.WriteString("  /mytx        我的流水\n")
		sb.WriteString("  /payto       团主收款账号\n")
		sb.WriteString("  /topup gcash 500   提交充值（方式：gcash / cash）\n\n")
	}

	if isLeader, _ := b.DB.HasRole(u.ID, model.RoleLeader); isLeader {
		sb.WriteString("团主\n")
		sb.WriteString("  /opentable   开桌（群内）\n")
		sb.WriteString("  /status      查看点餐情况，可加桌号查指定桌\n")
		sb.WriteString("  /extend      修改截止时间\n")
		sb.WriteString("  /closetable 桌号  结算\n")
		sb.WriteString("  /paid 桌号        代付扣款\n")
		sb.WriteString("  /ledtables   我开过的桌（私聊）\n")
		sb.WriteString("  /topups      审核充值（私聊）\n")
		sb.WriteString("  /leaderpanel 团主后台\n\n")
	}
	if isOwner, _ := b.DB.HasRole(u.ID, model.RoleShopOwner); isOwner {
		sb.WriteString("店主\n")
		sb.WriteString("  /mymenu      查看菜单    /menuhelp 菜单管理\n\n")
	}
	if b.Cfg.IsAdmin(u.TelegramUserID) {
		sb.WriteString("管理员\n")
		sb.WriteString("  /restaurants 餐馆列表   /newrestaurant 建店\n")
		sb.WriteString("  /panel       平台后台\n\n")
	}

	sb.WriteString("不是团主？私聊我发送 /becomeleader 即可开通。")

	return c.Send(sb.String(), b.keyboardFor(c, u))
}

func (b *Bot) claimRestaurant(c tele.Context, u *model.User, token string) error {
	r, err := b.DB.GetRestaurantByClaimToken(token)
	if err != nil {
		return c.Reply("认领链接无效或已被使用。")
	}
	if r.Status == model.RestaurantClaimed {
		return c.Reply(fmt.Sprintf("餐馆「%s」已被认领。", r.Name))
	}
	if err := b.DB.ClaimRestaurant(r.ID, u.ID); err != nil {
		return c.Reply("认领失败：" + err.Error())
	}
	if err := b.DB.GrantRole(u.ID, model.RoleShopOwner); err != nil {
		return c.Reply("授予店主角色失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("认领成功！您现在是「%s」的店主。\n\n下一步：/addmenu 录入菜单\n菜单管理帮助：/menuhelp\n\n收到拼团订单后我会私聊通知您。", r.Name))
}

func (b *Bot) handleBecomeLeader(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	has, err := b.DB.HasRole(u.ID, model.RoleLeader)
	if err != nil {
		return c.Reply("检查失败：" + err.Error())
	}
	if has {
		return c.Reply("您已经是团主了。在群里发送 /opentable 即可开桌。")
	}
	if err := b.DB.GrantRole(u.ID, model.RoleLeader); err != nil {
		return c.Reply("开通失败：" + err.Error())
	}
	return c.Reply(strings.Join([]string{
		"🎉 您已成为团主！建议先完成两项设置：",
		"",
		"1. /setaccount 设置收款账号",
		"   不设置的话，成员充值时不知道往哪转账。",
		"   例：/setaccount gcash 09171234567 | 张三",
		"",
		"2. /mytemplate 设置默认送餐信息（开桌时可直接沿用）",
		"",
		"之后即可：",
		"• 群里 /opentable 开桌组团点餐",
		"• /topups 审核成员充值    • /ledger 查看名下成员余额",
	}, "\n"))
}
