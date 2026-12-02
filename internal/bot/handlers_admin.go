package bot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

func (b *Bot) handleNewRestaurant(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	name := payloadOf(c)
	if name == "" {
		return c.Reply("用法：/newrestaurant 餐馆名\n例如：/newrestaurant 回家湘\n\n（直接跟名称即可，不需要加尖括号）")
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	id, err := b.DB.CreateRestaurant(name, u.ID)
	if err != nil {
		return c.Reply("创建失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("已创建餐馆「%s」，ID=%d（未认领）\n下一步：/claimlink %d 生成店主认领链接", name, id, id))
}

func (b *Bot) handleClaimLink(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/claimlink 餐馆ID\n例如：/claimlink 1\n\n用 /restaurants 查看餐馆 ID")
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐馆 ID，应为数字。\n用 /restaurants 查看餐馆 ID", arg))
	}
	r, err := b.DB.GetRestaurant(id)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐馆。用 /restaurants 查看现有餐馆", id))
	}
	if r.Status == model.RestaurantClaimed {
		return c.Reply(fmt.Sprintf("餐馆「%s」已被认领。\n如需转给他人，先执行 /unclaim %d 取消认领。", r.Name, r.ID))
	}
	token := randToken()
	if err := b.DB.SetRestaurantClaimToken(r.ID, token); err != nil {
		return c.Reply("生成链接失败：" + err.Error())
	}
	link := fmt.Sprintf("https://t.me/%s?start=claim_%s", b.TB.Me.Username, token)
	return c.Reply(fmt.Sprintf("请将此链接发给「%s」的店主，对方点击并 /start 即完成认领：\n%s", r.Name, link))
}

func (b *Bot) handleRestaurants(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	list, err := b.DB.ListRestaurants()
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(list) == 0 {
		return c.Reply("暂无餐馆。\n创建：/newrestaurant 餐馆名")
	}
	var sb strings.Builder
	sb.WriteString("【餐馆列表】\n")
	for _, r := range list {
		owner := "未认领"
		if r.OwnerUserID != 0 {
			if u, err := b.DB.GetUser(r.OwnerUserID); err == nil {
				owner = u.DisplayName
			}
		}
		line := fmt.Sprintf("#%d %s [%s] 店主：%s", r.ID, r.Name, r.Status, owner)
		if r.OrderContact != "" {
			line += " 下单联络人：" + r.OrderContact
		}
		sb.WriteString(line + "\n")
	}
	return c.Reply(sb.String())
}

// handleSetContact sets the per-restaurant Telegram contact shown after a
// successful group-buy. Usage: /setcontact <餐厅ID> @用户名
// Use "-" as the contact to clear it.
func (b *Bot) handleSetContact(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	fields := payloadFields(c)
	if len(fields) < 1 {
		return c.Reply("用法：/setcontact 餐厅ID @用户名\n例如：/setcontact 5 @zjf688\n清除：/setcontact 5 -")
	}
	id, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || id <= 0 {
		return c.Reply("餐厅 ID 必须是正整数。可发送 /restaurants 查看。")
	}
	rst, err := b.DB.GetRestaurant(id)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到餐厅 #%d。", id))
	}
	contact := ""
	if len(fields) > 1 {
		contact = strings.TrimSpace(fields[1])
	}
	if contact == "-" {
		contact = ""
	}
	if contact != "" && !strings.HasPrefix(contact, "@") {
		contact = "@" + contact
	}
	if err := b.DB.SetRestaurantOrderContact(id, contact); err != nil {
		return c.Reply("保存下单联络人失败：" + err.Error())
	}
	if contact == "" {
		return c.Reply(fmt.Sprintf("已清除「%s」的下单联络人。", rst.Name))
	}
	return c.Reply(fmt.Sprintf("已设置「%s」的下单联络人：%s", rst.Name, contact))
}

// handleUnclaimRestaurant releases a restaurant so it can be claimed by
// someone else. Menu and history are preserved.
func (b *Bot) handleUnclaimRestaurant(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/unclaim 餐馆ID\n例如：/unclaim 2\n\n用 /restaurants 查看餐馆 ID")
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐馆 ID，应为数字。", arg))
	}

	res, err := b.Svc.UnclaimRestaurant(id)
	if err != nil {
		return c.Reply(err.Error())
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ 已取消「%s」的认领。\n", res.Restaurant.Name)
	if res.PreviousOwner != nil {
		fmt.Fprintf(&sb, "原店主：%s\n", res.PreviousOwner.DisplayName)
	}
	if res.RoleRevoked {
		sb.WriteString("其店主权限已一并撤销（名下已无其他餐馆）。\n")
	}
	sb.WriteString("\n菜单与历史订单均已保留，新店主认领后可直接接手。\n")
	if res.ActiveTables > 0 {
		fmt.Fprintf(&sb, "\n⚠️ 仍有 %d 桌未结算完成，这些餐桌可正常结算，"+
			"但原店主不再收到订单通知。\n", res.ActiveTables)
	}
	fmt.Fprintf(&sb, "\n重新分配：/claimlink %d", res.Restaurant.ID)
	return c.Reply(sb.String())
}

// handleSetChatLeader reassigns the group's leader. Run in the group, either
// by replying to the new leader's message or with no argument to claim it
// yourself. Needed when the bound leader leaves or hands over.
func (b *Bot) handleSetChatLeader(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}

	// 仅平台管理员或现任团主可转让
	if !b.Cfg.IsAdmin(u.TelegramUserID) && chat.LeaderUserID != u.ID {
		if chat.LeaderUserID == 0 {
			return c.Reply("本群尚未设定团主。团主直接 /opentable 开桌即可自动绑定。")
		}
		return c.Reply("只有本群团主或平台管理员可以转让。\n" + b.otherLeaderMsg(chat))
	}

	target := extractMentionedUser(c)
	if target == nil {
		if r := c.Message().ReplyTo; r != nil && r.Sender != nil {
			target = r.Sender
		}
	}
	if target == nil {
		return c.Reply("用法：回复新团主的消息并发送 /setchatleader\n" +
			"（@提及仅在对方设置了公开用户名时有效，回复消息更可靠）\n\n" +
			"释放本群团主：/unsetchatleader")
	}

	newLeader, err := b.DB.GetOrCreateUser(target.ID, strings.TrimSpace(target.FirstName+" "+target.LastName))
	if err != nil {
		return c.Reply("处理用户失败：" + err.Error())
	}
	// 目标必须已经是团主，否则绑定后仍开不了桌
	isLeader, err := b.DB.HasRole(newLeader.ID, model.RoleLeader)
	if err != nil {
		return c.Reply("检查权限失败：" + err.Error())
	}
	if !isLeader {
		return c.Reply(fmt.Sprintf("%s 还不是团主，无法接管本群。\n请其先私聊我发送 /becomeleader。",
			newLeader.DisplayName))
	}

	if err := b.DB.TransferChatLeader(chat.ID, newLeader.ID); err != nil {
		return c.Reply("转让失败：" + err.Error())
	}
	logx.Info("转让群团主", "chat_id", chat.ID, "from", chat.LeaderUserID,
		"to", newLeader.ID, "operator", u.ID)
	return c.Send(fmt.Sprintf("✅ 本群团主已变更为 %s。", newLeader.DisplayName))
}

// handleUnsetChatLeader releases the group so the next leader to open a table
// claims it.
func (b *Bot) handleUnsetChatLeader(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	if chat.LeaderUserID == 0 {
		return c.Reply("本群尚未设定团主。")
	}
	if !b.Cfg.IsAdmin(u.TelegramUserID) && chat.LeaderUserID != u.ID {
		return c.Reply("只有本群团主或平台管理员可以释放。\n" + b.otherLeaderMsg(chat))
	}
	if err := b.DB.UnbindChatLeader(chat.ID); err != nil {
		return c.Reply("释放失败：" + err.Error())
	}
	logx.Info("释放群团主", "chat_id", chat.ID, "previous_leader", chat.LeaderUserID, "operator", u.ID)
	return c.Send("已释放本群团主，下一位开桌的团主将自动接管。")
}

// handleChatLeader reports who currently owns the group.
func (b *Bot) handleChatLeader(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	if chat.LeaderUserID == 0 {
		return c.Reply("本群尚未设定团主。团主 /opentable 开桌后将自动绑定。")
	}
	owner, err := b.DB.GetUser(chat.LeaderUserID)
	if err != nil {
		return c.Reply("查询团主失败：" + err.Error())
	}
	msg := fmt.Sprintf("本群团主：%s", owner.DisplayName)
	if chat.LeaderBoundAt != nil {
		msg += fmt.Sprintf("\n绑定于 %s", chat.LeaderBoundAt.Format("2006-01-02 15:04"))
	}
	return c.Reply(msg)
}

func (b *Bot) handleDisableRestaurant(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/disablerestaurant 餐馆ID\n例如：/disablerestaurant 1")
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐馆 ID，应为数字。", arg))
	}
	if err := b.DB.DisableRestaurant(id); err != nil {
		return c.Reply("操作失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("餐馆 #%d 已禁用。", id))
}

// handleRefund reverses a wrongfully settled table: every paid bill on it is
// refunded to the member's wallet and the table is marked cancelled. Scoped
// to platform admins and private chat because this moves real money outside
// the normal order flow — it exists specifically to correct mistakes like
// /paid having settled the wrong round.
func (b *Bot) handleRefund(c tele.Context) error {
	if !b.requireAdmin(c) {
		return nil
	}
	if !b.requirePrivate(c) {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/refund 餐桌ID\n例如：/refund 8\n\n" +
			"仅对已结算（settled）的餐桌生效：退回该桌全部已扣款账单，餐桌随后标记为已取消。")
	}
	tableID, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐桌 ID，应为数字。", arg))
	}

	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	t, err := b.DB.GetDiningTable(tableID)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐桌。", tableID))
	}

	results, err := b.Svc.RefundTable(tableID, u.ID)
	if err != nil {
		return c.Reply(err.Error())
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "↩️ 已退款\n\n餐桌：%s\n\n", t.Name)
	for _, r := range results {
		fmt.Fprintf(&sb, "%s 退 %s，余额 %s\n", r.DisplayName, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2))
	}
	sb.WriteString("\n餐桌已标记为已取消。")

	// 逐一私聊通知，避免成员对着账单流水一头雾水
	for _, r := range results {
		member, merr := b.DB.GetUser(r.UserID)
		if merr != nil || member.TelegramChatID == 0 {
			continue
		}
		b.notify(member.TelegramChatID, fmt.Sprintf(
			"↩️ 您在餐桌「%s」的消费 %s 已退款，当前余额 %s。\n（该桌因系统误操作被撤销结算，抱歉造成困扰）",
			t.Name, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2)))
	}

	logx.Info("退款操作", "table_id", tableID, "operator", u.ID, "refunds", len(results))
	return c.Send(sb.String())
}

// Shop owner menu management

func (b *Bot) handleAddMenu(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	r, err := b.DB.GetRestaurantByOwner(u.ID)
	if err != nil {
		return c.Reply("您还没有认领任何餐馆。请向管理员索取认领链接。")
	}
	b.setSession(u.TelegramUserID, &session{Kind: sessAddMenu, RestaurantID: r.ID})
	return c.Reply(fmt.Sprintf("进入「%s」菜单录入模式。\n每行发送：菜名 价格 [单位]，例如：\n红烧肉 38 份\n\n完成后发送 /done", r.Name))
}

// handleAddMenuLine records one menu entry. line is the user's input,
// supplied either as a plain message or via /pick.
func (b *Bot) handleAddMenuLine(c tele.Context, s *session, line string) error {
	fields := strings.Fields(normalizeSpaces(line))
	if len(fields) < 2 {
		return c.Reply("格式错误，应为：菜名 价格 [单位]")
	}

	var name, unit string
	var price decimal.Decimal
	var err error

	if price, err = decimal.NewFromString(fields[len(fields)-1]); err == nil {
		name = strings.Join(fields[:len(fields)-1], " ")
		unit = "份"
	} else if len(fields) >= 3 {
		if price, err = decimal.NewFromString(fields[len(fields)-2]); err != nil {
			return c.Reply("价格格式错误")
		}
		name = strings.Join(fields[:len(fields)-2], " ")
		unit = fields[len(fields)-1]
	} else {
		return c.Reply("价格格式错误")
	}

	if name == "" {
		return c.Reply("菜名不能为空")
	}
	if _, err := b.DB.AddMenuItem(s.RestaurantID, name, price, unit); err != nil {
		return c.Reply("添加失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("已添加：%s - %s/%s", name, price.StringFixed(2), unit))
}

func (b *Bot) handleDone(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	s, ok := b.getSession(u.TelegramUserID)
	if !ok || s.Kind != sessAddMenu {
		return c.Reply("当前没有进行中的菜单录入。")
	}
	b.clearSession(u.TelegramUserID)

	r, err := b.DB.GetRestaurant(s.RestaurantID)
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}
	items, err := b.DB.ListMenuItems(s.RestaurantID)
	if err != nil {
		return c.Reply("查询菜单失败：" + err.Error())
	}
	if err := c.Reply(fmt.Sprintf("菜单录入完成，共 %d 道菜。\n修改价格用 /setprice，更多操作见 /menuhelp", len(items))); err != nil {
		return err
	}
	return b.sendMenu(c, r.Name, items)
}

func (b *Bot) handleMyMenu(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	r, err := b.DB.GetRestaurantByOwner(u.ID)
	if err != nil {
		return c.Reply("您还没有认领任何餐馆。")
	}
	items, err := b.DB.ListMenuItems(r.ID)
	if err != nil {
		return c.Reply("查询菜单失败：" + err.Error())
	}
	if len(items) == 0 {
		return c.Reply(fmt.Sprintf("「%s」还没有菜品，使用 /addmenu 录入。", r.Name))
	}
	return b.sendMenu(c, r.Name, items)
}

func (b *Bot) handleOrders(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	r, err := b.DB.GetRestaurantByOwner(u.ID)
	if err != nil {
		return c.Reply("您还没有认领任何餐馆。")
	}
	orders, err := b.DB.ListOrdersByRestaurant(r.ID, 10)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(orders) == 0 {
		return c.Reply("暂无订单。")
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【%s 最近订单】\n\n", r.Name)
	for _, o := range orders {
		fmt.Fprintf(&sb, "#%d %s 合计 %s\n", o.ID, o.SentAt.Format("2006-01-02 15:04"), o.TotalAmount.StringFixed(2))
	}
	return c.Reply(sb.String())
}
