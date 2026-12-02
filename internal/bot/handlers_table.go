package bot

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// open-table wizard steps
const (
	otStepName = iota
	otStepRestaurant
	otStepMinQty
	otStepDeadline
	otStepCutoff
	otStepDelivery
)

// parseCutoff reads a supplement cutoff time-of-day ("09:00", "9:00", "0900")
// as minutes since midnight. "默认"/"缺省" or empty uses the default 09:00.
func parseCutoff(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "默认" || s == "缺省" {
		return domain.DefaultSupplementCutoffMinutes, nil
	}
	for _, layout := range []string{"15:04", "15", "1504"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Hour()*60 + t.Minute(), nil
		}
	}
	return 0, fmt.Errorf("时间格式错误")
}

// formatCutoff renders minutes-since-midnight as "HH:MM".
func formatCutoff(minutes int) string {
	if minutes < 0 || minutes >= 24*60 {
		minutes = domain.DefaultSupplementCutoffMinutes
	}
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

func (b *Bot) handleOpenTable(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	if !b.requireLeader(c, u) {
		return nil
	}

	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	if !b.ensureChatLeader(c, chat, u) {
		return nil
	}
	if existing, err := b.DB.GetOpenTableByChat(chat.ID); err == nil && existing != nil {
		return c.Reply(fmt.Sprintf("本群已有进行中的餐桌「%s」，请先 /closetable 结算或 /canceltable 取消。", existing.Name))
	}

	b.setSession(u.TelegramUserID, &session{Kind: sessOpenTable, Step: otStepName, ChatID: c.Chat().ID})
	return c.Reply(fmt.Sprintf("【开桌 1/6】请输入餐桌名，直接回复“默认”使用「%s」：%s",
		domain.DefaultTableName(time.Now()), b.answerHint()))
}

// ensureChatLeader enforces one leader per group. The first leader to open a
// table claims the group; afterwards only they (or a platform admin) may open
// one. Without this any leader could open tables in any group they happen to
// be in, and members would face competing tables from different leaders.
func (b *Bot) ensureChatLeader(c tele.Context, chat *model.Chat, u *model.User) bool {
	if chat.LeaderUserID == u.ID {
		return true
	}

	if chat.LeaderUserID == 0 {
		bound, err := b.DB.BindChatLeader(chat.ID, u.ID)
		if err != nil {
			_ = c.Reply("绑定群团主失败：" + err.Error())
			return false
		}
		if !bound {
			// 并发下被他人抢先，重新读取后按已绑定处理
			if fresh, err := b.DB.GetChatByID(chat.ID); err == nil {
				chat = fresh
			}
			if chat.LeaderUserID == u.ID {
				return true
			}
			_ = c.Reply(b.otherLeaderMsg(chat))
			return false
		}
		chat.LeaderUserID = u.ID
		logx.Info("群已绑定团主", "chat_id", chat.ID, "telegram_chat_id", chat.TelegramChatID,
			"leader_id", u.ID, "leader", u.DisplayName)
		_ = c.Send(fmt.Sprintf("本群团主已设为 %s，之后仅其可开桌。\n如需更换，请管理员执行 /setchatleader", u.DisplayName))
		return true
	}

	// 管理员可越过绑定，便于处理团主失联等情况
	if b.Cfg.IsAdmin(u.TelegramUserID) {
		return true
	}
	_ = c.Reply(b.otherLeaderMsg(chat))
	return false
}

func (b *Bot) otherLeaderMsg(chat *model.Chat) string {
	name := "其他团主"
	if owner, err := b.DB.GetUser(chat.LeaderUserID); err == nil && owner.DisplayName != "" {
		name = owner.DisplayName
	}
	return fmt.Sprintf("本群的团主是 %s，只有该团主可以开桌。\n如需更换，请管理员执行 /setchatleader", name)
}

// requireChatLeader guards table lifecycle actions: only the group's leader
// (or an admin) may close, cancel or settle.
func (b *Bot) requireChatLeader(c tele.Context, chat *model.Chat, u *model.User, action string) bool {
	if b.Cfg.IsAdmin(u.TelegramUserID) {
		return true
	}
	if chat.LeaderUserID != 0 && chat.LeaderUserID == u.ID {
		return true
	}
	if chat.LeaderUserID == 0 {
		_ = c.Reply("本群尚未设定团主，请先由团主 /opentable 开桌。")
		return false
	}
	_ = c.Reply(fmt.Sprintf("只有本群团主可以%s。\n%s", action, b.otherLeaderMsg(chat)))
	return false
}

// answerHint tells users how to answer a wizard step. When group privacy mode
// is on the bot cannot see plain messages, so they must prefix answers with
// /pick for the wizard to receive them.
func (b *Bot) answerHint() string {
	if b.TB.Me.CanReadMessages {
		return ""
	}
	return "\n（直接回复数字我收不到，请用 /pick 1 这样的格式作答）"
}

// handlePick lets users answer wizard prompts as a command, which works even
// when group privacy mode hides plain messages from the bot.
func (b *Bot) handlePick(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	answer := payloadOf(c)
	if answer == "" {
		return c.Reply("用法：/pick 你的回答\n例如：/pick 1")
	}
	s, ok := b.getSession(u.TelegramUserID)
	if !ok {
		return c.Reply("当前没有进行中的流程。群里发送 /opentable 开桌。")
	}

	switch s.Kind {
	case sessOpenTable:
		if c.Chat() == nil || c.Chat().ID != s.ChatID {
			return c.Reply("请在发起开桌的群里作答。")
		}
		return b.handleOpenTableStep(c, s, answer)
	case sessTemplate:
		return b.handleTemplateStep(c, s, answer)
	case sessAddMenu:
		return b.handleAddMenuLine(c, s, answer)
	}
	return c.Reply("当前流程不需要作答。")
}

// handleOpenTableStep advances the open-table wizard. answer is the user's
// input, supplied either as a plain message or via /pick.
func (b *Bot) handleOpenTableStep(c tele.Context, s *session, answer string) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	text := strings.TrimSpace(normalizeSpaces(answer))

	switch s.Step {
	case otStepName:
		if text == "" || text == "默认" || text == "缺省" {
			s.Data["table_name"] = domain.DefaultTableName(time.Now())
		} else {
			s.Data["table_name"] = text
		}
		s.Step = otStepRestaurant
		b.setSession(u.TelegramUserID, s)
		return b.openTableRestaurantPrompt(c)

	case otStepRestaurant:
		restaurants, err := b.DB.ListClaimedRestaurants()
		if err != nil {
			return c.Reply("查询餐馆失败：" + err.Error())
		}
		idx, err := strconv.Atoi(text)
		if err != nil || idx < 1 || idx > len(restaurants) {
			return c.Reply("请输入有效的餐馆编号。" + b.answerHint())
		}
		s.RestaurantID = restaurants[idx-1].ID
		s.Step = otStepMinQty
		b.setSession(u.TelegramUserID, s)
		return c.Reply(fmt.Sprintf("已选择「%s」。\n\n【开桌 3/6】请输入拼饭最少份数（达不到则流团）：%s",
			restaurants[idx-1].Name, b.answerHint()))

	case otStepMinQty:
		qty, err := strconv.ParseInt(text, 10, 64)
		if err != nil || qty <= 0 {
			return c.Reply("请输入大于 0 的整数。" + b.answerHint())
		}
		s.Data["min_qty"] = text
		s.Step = otStepDeadline
		b.setSession(u.TelegramUserID, s)
		return c.Reply("【开桌 4/6】请输入拼饭截止时间，例如 11:30 或 2026-08-28 11:30：" + b.answerHint())

	case otStepDeadline:
		deadline, err := parseDeadline(text)
		if err != nil {
			return c.Reply("时间格式错误，请输入如 11:30 或 2026-08-28 11:30" + b.answerHint())
		}
		if deadline.Before(time.Now()) {
			return c.Reply("截止时间不能早于当前时间。" + b.answerHint())
		}
		s.Data["deadline"] = deadline.Format(time.RFC3339)
		s.Step = otStepCutoff
		b.setSession(u.TelegramUserID, s)
		return c.Reply(fmt.Sprintf("【开桌 5/6】请输入补餐截止时间，例如 09:00（直接回复“默认”用 %s）：%s",
			formatCutoff(domain.DefaultSupplementCutoffMinutes), b.answerHint()))

	case otStepCutoff:
		cutoff, err := parseCutoff(text)
		if err != nil {
			return c.Reply("时间格式错误，请输入如 09:00（24 小时制）" + b.answerHint())
		}
		s.Data["supplement_cutoff"] = strconv.Itoa(cutoff)
		s.Step = otStepDelivery
		b.setSession(u.TelegramUserID, s)

		tpl, err := b.DB.GetLeaderTemplate(u.ID)
		if err == sql.ErrNoRows {
			return c.Reply("【开桌 6/6】您还没有默认送餐信息。\n请按以下格式一次性输入（用 | 分隔，留空用 -）：\n\n送餐地址 | 送餐时间 | 联系人 | 联系电话 | 联系时间\n\n例如：\n公司前台 | 12:00 | 张三 | 09171234567 | 11:00-12:00" + b.answerHint())
		}
		if err != nil {
			return c.Reply("查询模板失败：" + err.Error())
		}
		s.Data["tpl_address"] = tpl.DeliveryAddress
		s.Data["tpl_delivery_time"] = tpl.DeliveryTime
		s.Data["tpl_contact_name"] = tpl.ContactName
		s.Data["tpl_contact_phone"] = tpl.ContactPhone
		s.Data["tpl_contact_time"] = tpl.ContactTime
		b.setSession(u.TelegramUserID, s)

		return c.Reply(fmt.Sprintf(strings.Join([]string{
			"【开桌 6/6】默认送餐信息如下：",
			"送餐地址：%s",
			"送餐时间：%s",
			"联系人：%s",
			"联系电话：%s",
			"联系时间：%s",
			"",
			"回复「确认」沿用，或按格式覆盖：",
			"送餐地址 | 送餐时间 | 联系人 | 联系电话 | 联系时间",
		}, "\n"), dash(tpl.DeliveryAddress), dash(tpl.DeliveryTime), dash(tpl.ContactName),
			dash(tpl.ContactPhone), dash(tpl.ContactTime)) + b.answerHint())

	case otStepDelivery:
		var addr, dtime, cname, cphone, ctime string
		if text == "确认" || text == "确定" {
			addr = s.Data["tpl_address"]
			dtime = s.Data["tpl_delivery_time"]
			cname = s.Data["tpl_contact_name"]
			cphone = s.Data["tpl_contact_phone"]
			ctime = s.Data["tpl_contact_time"]
		} else {
			// 中文输入法下分隔符常打成全角竖线
			parts := strings.Split(strings.ReplaceAll(text, "｜", "|"), "|")
			if len(parts) != 5 {
				return c.Reply("格式错误，需要 5 段用 | 分隔：\n送餐地址 | 送餐时间 | 联系人 | 联系电话 | 联系时间" + b.answerHint())
			}
			clean := func(i int) string {
				v := strings.TrimSpace(parts[i])
				if v == "-" {
					return ""
				}
				return v
			}
			addr, dtime, cname, cphone, ctime = clean(0), clean(1), clean(2), clean(3), clean(4)
		}
		return b.finishOpenTable(c, s, u, addr, dtime, cname, cphone, ctime)
	}
	return nil
}

func (b *Bot) openTableRestaurantPrompt(c tele.Context) error {
	restaurants, err := b.DB.ListClaimedRestaurants()
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}
	var sb strings.Builder
	sb.WriteString("【开桌 2/6】请选择餐馆，回复编号：\n")
	for i, r := range restaurants {
		fmt.Fprintf(&sb, "%d. %s\n", i+1, r.Name)
	}
	sb.WriteString(b.answerHint())
	return c.Reply(sb.String())
}

func (b *Bot) finishOpenTable(c tele.Context, s *session, u *model.User,
	addr, dtime, cname, cphone, ctime string) error {

	b.clearSession(u.TelegramUserID)

	minQty, _ := strconv.ParseInt(s.Data["min_qty"], 10, 64)
	cutoff, _ := strconv.Atoi(s.Data["supplement_cutoff"])
	deadline, err := time.Parse(time.RFC3339, s.Data["deadline"])
	if err != nil {
		return c.Reply("内部错误：截止时间解析失败，请重新 /opentable")
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}

	// 建桌逻辑收敛到 Service.OpenTable，网站开桌复用同一入口与校验
	t, err := b.Svc.OpenTable(domain.OpenTableInput{
		ChatID:                  chat.ID,
		LeaderUserID:            u.ID,
		RestaurantID:            s.RestaurantID,
		Name:                    s.Data["table_name"],
		MinQuantity:             minQty,
		Deadline:                deadline,
		DeliveryAddress:         addr,
		DeliveryTime:            dtime,
		ContactName:             cname,
		ContactPhone:            cphone,
		ContactTime:             ctime,
		SupplementCutoffMinutes: cutoff,
	})
	if err != nil {
		return c.Reply("开桌失败：" + err.Error())
	}
	tableID := t.ID

	restaurant, err := b.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}
	items, err := b.DB.ListMenuItems(restaurant.ID)
	if err != nil {
		return c.Reply("查询菜单失败：" + err.Error())
	}
	if len(items) == 0 {
		return c.Reply(fmt.Sprintf("已开桌，但「%s」暂无菜品，请联系店主录入菜单。", restaurant.Name))
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "🍚 开桌成功！#%d\n\n", tableID)
	fmt.Fprintf(&sb, "餐桌：%s\n餐馆：%s\n", t.Name, restaurant.Name)
	fmt.Fprintf(&sb, "拼饭门槛：%d 份\n截止时间：%s\n", minQty, deadline.Format("2006-01-02 15:04"))
	fmt.Fprintf(&sb, "送餐地址：%s\n送餐时间：%s\n", dash(addr), dash(dtime))
	fmt.Fprintf(&sb, "菜品数：%d\n\n%s", len(items), b.orderHint())

	// 开桌公告是成员点餐的入口，按钮放这里最省事
	announcement, err := b.TB.Send(c.Chat(), sb.String(), b.groupKeyboard())
	if err != nil {
		return err
	}
	// pin the announcement so latecomers see the deadline without scrolling
	if b.pinMessage(announcement) {
		if err := b.DB.SetTablePinnedMessage(tableID, announcement.ID); err != nil {
			logx.Warn("记录置顶消息失败", "table_id", tableID, "err", err.Error())
		}
	} else {
		_ = c.Send("提示：把我设为群管理员后，开桌公告会自动置顶。")
	}
	return b.sendMenu(c, restaurant.Name, items)
}

// handleCloseTable evaluates the group-buy for a specific table and, on
// success, forwards the order to the shop. The table number (桌号 = table ID)
// is required: a group may keep several tables around at once (an older
// order_sent round while a new one collects), so the leader must name which
// table to close rather than the bot guessing the currently-open one.
func (b *Bot) handleCloseTable(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "结算") {
		return nil
	}
	arg := payloadOf(c)
	if arg == "" {
		return c.Reply("用法：/closetable 桌号\n例如：/closetable 8\n\n用 /status 查看本群餐桌的桌号。")
	}
	t, err := b.resolveGroupTable(arg, chat.ID)
	if err != nil {
		return c.Reply(err.Error())
	}
	return b.evaluateAndAnnounce(t, c.Chat().ID, true)
}

// evaluateAndAnnounce runs the group-buy judgement, announces the outcome to
// the group and, on success, forwards the order to the shop owner. force=true
// is a deliberate leader close (/closetable): the round counts as 成团下单
// regardless of the threshold. force=false is the automatic deadline sweep,
// which flops the round when it hasn't reached its minimum quantity.
func (b *Bot) evaluateAndAnnounce(t *model.DiningTable, telegramChatID int64, force bool) error {
	var res *domain.CloseResult
	var err error
	if force {
		res, err = b.Svc.CloseTableManually(t)
	} else {
		res, err = b.Svc.EvaluateTable(t)
	}
	if err != nil {
		b.notifyChat(telegramChatID, "结算失败："+err.Error())
		return nil
	}

	// the table is no longer collecting orders, so drop the pinned notice
	b.unpinTableAnnouncement(t.ID, telegramChatID)

	if !res.Succeeded {
		b.notifyChat(telegramChatID, fmt.Sprintf(
			"😢 拼饭失败\n\n餐桌：%s\n已点 %d 份，未达门槛 %d 份，本次不下单。\n\n"+
				"点单记录已保留。团主可延长时间再拼一次：\n"+
				"  /reopen 13:00        延到 13:00\n"+
				"  /reopen 13:00 %d     同时把门槛降到 %d 份",
			t.Name, res.TotalQty, t.MinQuantity, res.TotalQty, res.TotalQty))
		return nil
	}

	headline := "🎉 拼饭成功！"
	if force {
		// 主动截单：可能并未达到门槛，用「提前截单」而非「拼饭成功」以免误导成员
		headline = "✅ 团主已提前截单并下单"
	}
	summary := domain.FormatTableSummary(t, res.Dishes, res.Persons, res.GrandTotal, res.TotalQty)
	if res.FreeRice > 0 {
		summary += fmt.Sprintf("\n\n赠送米饭：%d 份", res.FreeRice)
	}
	b.notifyChat(telegramChatID, fmt.Sprintf("%s\n\n%s\n%s正在向餐馆下单…",
		headline, summary, restaurantContactLine(res.Restaurant)))

	// deliver the order to the shop owner, and give the leader a copy. A
	// failure here no longer gives up: deliverOrderWithRetry keeps trying in
	// the background (see its doc comment) until the order actually lands —
	// this is what #21 needed on 2026-09-16, when a few minutes of Telegram
	// flakiness left the order stuck undelivered with nothing retrying it.
	//
	// onDelivered fires exactly once, whether delivery succeeds on the first
	// synchronous attempt or only after retrying — either way that's the
	// single moment MarkOrderSent should run, since it's what actually opens
	// the table's post-order supplement window.
	onDelivered := func(delivery deliveryResult) {
		b.notifyChat(telegramChatID, delivery.GroupMessage+b.markOrderSentAndFollowUp(t.ID))
	}
	delivery := b.deliverOrderWithRetry(notifyKindOrderOwner, t, res.Restaurant, res.OrderText, "", onDelivered)
	if delivery.OwnerOK {
		onDelivered(delivery)
	} else {
		b.notifyChat(telegramChatID, delivery.GroupMessage+
			"\n\n⏳ 订单已进入持久化重试队列（最长 5 分钟一次），送达后会在本群通知。")
	}
	return nil
}

// markOrderSentAndFollowUp is called exactly once, at the moment an order
// actually reaches the shop owner (whether on the first attempt or after
// background retries) — see evaluateAndAnnounce. It flips the table to
// order_sent (opening the post-order supplement window) and returns the text
// to append after the delivery confirmation.
func (b *Bot) markOrderSentAndFollowUp(tableID int64) string {
	if err := b.Svc.MarkOrderSent(tableID); err != nil {
		return "\n\n⚠️ 订单已发送，但状态更新失败：" + err.Error()
	}
	return b.orderSentFollowUpText(tableID)
}

// orderSentFollowUpText builds the "what now" hint appended after an order
// reaches the shop. Shared by the inline path and the outbox hook.
func (b *Bot) orderSentFollowUpText(tableID int64) string {
	// 已取消补餐：发单后不再接受加点，团主代付 /paid 即可结算。
	return "\n已按当前点单生成应收账单，团主代付后发送 /paid 自动扣款。"
}

// deliveryResult describes how an order delivery went and what to say in the
// group about it.
type deliveryResult struct {
	OwnerOK      bool
	GroupMessage string

	// OwnerNeverLinked marks a failure that retrying can never fix: the shop
	// owner has simply never opened a private chat with the bot, so
	// Telegram will keep refusing the send no matter how many times it's
	// attempted. Distinguishes this from a transient network/timeout
	// failure, which is worth retrying (see retryableDelivery).
	OwnerNeverLinked bool
}

// deliverOrder sends the order to the shop owner and a copy to the leader, so
// the leader has the full text to hand without the group having to carry it.
// prefix marks resends.
func (b *Bot) deliverOrder(t *model.DiningTable, rst *model.Restaurant,
	orderText, prefix string) deliveryResult {
	return b.deliverOrderAttempt(t, rst, orderText, prefix, true)
}

// deliverOrderAttempt is the shared implementation behind deliverOrder.
// notifyLeaderOnFail controls whether a failed attempt privately copies the
// full order text to the leader as a fallback — deliverOrderWithRetry passes
// false for every retry past the first so a prolonged outage (backing off to
// once every 5 minutes) doesn't flood the leader with the same "here's the
// order, forward it yourself" message over and over.
func (b *Bot) deliverOrderAttempt(t *model.DiningTable, rst *model.Restaurant,
	orderText, prefix string, notifyLeaderOnFail bool) deliveryResult {

	leader, lerr := b.DB.GetUser(t.LeaderUserID)
	leaderReachable := lerr == nil && leader.TelegramChatID != 0

	// 团主留底：即使店主那边没收到，团主手上也有完整订单可转发
	copyToLeader := func(head string) {
		if !leaderReachable || !notifyLeaderOnFail {
			return
		}
		_ = b.notifyErr(leader.TelegramChatID, head+orderText)
	}

	owner, oerr := b.DB.GetUser(rst.OwnerUserID)
	if oerr != nil || owner.TelegramChatID == 0 {
		copyToLeader(fmt.Sprintf("⚠️ 店主未与机器人建立私聊，未能自动送达。\n%s"+
			"请手动把以下订单发给「%s」：\n\n", restaurantContactLine(rst), rst.Name))
		return deliveryResult{OwnerNeverLinked: true, GroupMessage: b.manualHint(rst, leaderReachable,
			"店主尚未与机器人建立私聊")}
	}

	if err := b.notifyErr(owner.TelegramChatID, prefix+orderText); err != nil {
		copyToLeader(fmt.Sprintf("⚠️ 自动发送给「%s」失败：%v\n%s"+
			"请手动把以下订单发给餐馆：\n\n", rst.Name, err, restaurantContactLine(rst)))
		return deliveryResult{GroupMessage: b.manualHint(rst, leaderReachable,
			fmt.Sprintf("发送失败：%v", err))}
	}

	// 团主留底副本：即便是重试后才成功，也一定要发一次，否则团主手上永远
	// 拿不到这份订单全文
	if leaderReachable {
		_ = b.notifyErr(leader.TelegramChatID, fmt.Sprintf("📋 已发给「%s」的订单副本：\n\n", rst.Name)+orderText)
	}

	msg := fmt.Sprintf("✅ 订单已发送给「%s」（%s）。\n", rst.Name, owner.DisplayName)
	msg += restaurantContactLine(rst)
	if leaderReachable {
		msg += "\n订单副本已私聊发给团主。"
	} else {
		msg += "\n团主私聊我一次即可收到订单副本。"
	}
	msg += "\n若餐馆未收到，可用 /resend 重发。"
	return deliveryResult{OwnerOK: true, GroupMessage: msg}
}

// manualHint builds the group message for a failed delivery. The order text
// itself goes to the leader privately, not into the group.
func (b *Bot) manualHint(rst *model.Restaurant, leaderReachable bool, reason string) string {
	msg := fmt.Sprintf("⚠️ 未能自动送达「%s」：%s\n", rst.Name, reason)
	msg += restaurantContactLine(rst)
	if leaderReachable {
		msg += "订单全文已私聊发给团主，请手动转发给餐馆。"
	} else {
		msg += "请团主私聊我发送 /resend 获取订单全文，再手动转发给餐馆。"
	}
	return msg
}

// restaurantContactLine renders the restaurant's ordering contact for group
// messages. Returns "" when unset.
func restaurantContactLine(rst *model.Restaurant) string {
	if rst == nil {
		return ""
	}
	contact := strings.TrimSpace(rst.OrderContact)
	if contact == "" {
		return ""
	}
	if !strings.HasPrefix(contact, "@") {
		contact = "@" + contact
	}
	return "下单联络人：" + contact + "\n"
}

// deliverOrderWithRetry attempts delivery once inline; if it fails for a
// reason retrying can fix (the shop owner unreachable right now, not "never
// linked to the bot" — see retryableDelivery), the message is enqueued into
// the durable outbox and retried there with exponential backoff until it
// lands — including across process restarts.
//
// onDelivered is invoked by the caller when the inline attempt succeeds; when
// the outbox delivers later, the hook registered for `kind` runs instead (see
// onOrderOwnerDelivered). This replaces the earlier in-memory goroutine retry,
// which lost its queue on restart — the failure mode behind the 2026-09-16
// table #21 incident.
func (b *Bot) deliverOrderWithRetry(kind string, t *model.DiningTable, rst *model.Restaurant,
	orderText, prefix string, onDelivered func(deliveryResult)) deliveryResult {

	delivery := b.deliverOrderAttempt(t, rst, orderText, prefix, true)
	if delivery.OwnerOK {
		return delivery
	}
	if !retryableDelivery(delivery) || b.Notifier == nil {
		return delivery
	}
	// 队列里已有同一桌的同类通知时直接复用，避免重复投递
	if pending, err := b.DB.HasPendingNotification(kind, "table", t.ID); err == nil && pending {
		return delivery
	}
	owner, err := b.DB.GetUser(rst.OwnerUserID)
	if err != nil || owner.TelegramChatID == 0 {
		return delivery
	}
	if _, err := b.Notifier.Enqueue(&model.Notification{
		Channel:  model.NotifyTelegramUser,
		TargetID: owner.TelegramChatID,
		Kind:     kind,
		RefType:  "table",
		RefID:    t.ID,
		Payload:  prefix + orderText,
	}); err != nil {
		logx.Error("订单入队 outbox 失败", "table_id", t.ID, "kind", kind, "err", err.Error())
	} else {
		logx.Info("订单已入队 outbox，将持久化重试", "table_id", t.ID, "kind", kind)
	}
	return delivery
}

// retryableDelivery reports whether a failed delivery is worth retrying.
// "Shop owner has never opened a private chat with the bot" is a
// configuration problem retrying can never fix — Telegram will keep
// rejecting it forever — so only network/timeout-style failures (the
// send-to-owner branch of deliverOrder) qualify.
func retryableDelivery(d deliveryResult) bool {
	return !d.OwnerOK && !d.OwnerNeverLinked
}

// handleResend re-delivers the most recent order to the shop owner and sends
// the leader a copy. In private chat it also prints the full order, which is
// how a leader retrieves the text for manual forwarding. Like the automatic
// path (evaluateAndAnnounce), a transient failure here keeps retrying in the
// background instead of requiring the leader to run /resend over and over.
func (b *Bot) handleResend(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}

	t, err := b.resendTargetTable(c, u)
	if err != nil {
		return c.Reply(err.Error())
	}
	if t == nil {
		return nil // 权限不足，提示已发出
	}

	orders, err := b.DB.ListOrdersByTable(t.ID)
	if err != nil || len(orders) == 0 {
		return c.Reply(fmt.Sprintf("餐桌「%s」还没有生成订单。\n拼饭成功后才会下单。", t.Name))
	}
	order := orders[0]

	rst, err := b.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}

	// 后台重试成功后要通知去哪：群里发起就回群里，私聊发起（团主专属，
	// 见 resendTargetTable）就私聊回团主自己
	notifyTarget := u.TelegramChatID
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		notifyTarget = c.Chat().ID
	}

	// /resend 原本假定桌子早已是 order_sent（只是单纯把原文再发一次）；
	// 但一张 succeeded 状态的桌子，如果此前发单一直失败，/resend 可能是
	// 订单第一次真正送达店主的时刻，这时必须补上原本该由
	// evaluateAndAnnounce 完成的状态流转，否则订单送达了但 /paid 会一直
	// 报「当前状态：拼饭成功」拒绝结算（2026-09-17 桌 #21 的教训）。
	markSentIfNeeded := func() string {
		if t.Status == model.TableSucceeded {
			return b.markOrderSentAndFollowUp(t.ID)
		}
		return ""
	}
	onDelivered := func(d deliveryResult) {
		b.notifyChat(notifyTarget, "【重发订单】"+d.GroupMessage+markSentIfNeeded())
	}
	res := b.deliverOrderWithRetry(notifyKindOrderOwner, t, rst,
		order.SummaryText, "【重发订单】\n\n", onDelivered)

	inPrivate := c.Chat() != nil && c.Chat().Type == tele.ChatPrivate
	msg := res.GroupMessage
	if res.OwnerOK {
		// 首次同步尝试就成功：deliverOrderWithRetryKey 不会调用 onDelivered
		// （那只在后台重试异步成功时触发），这里要自己补上同样的收尾
		msg += markSentIfNeeded()
	} else if retryableDelivery(res) {
		msg += "\n\n⏳ 我会自动持续重试发送（间隔逐步拉长，最长 5 分钟一次），发送成功后会通知。"
	}
	// 私聊里连同全文一起给出，方便团主直接复制转发
	if inPrivate {
		return c.Reply(msg + "\n\n" + order.SummaryText)
	}
	return c.Reply(msg)
}

// resendTargetTable resolves which table to resend for, honouring the
// group-leader rule in groups and falling back to the leader's own latest
// table in private chat.
func (b *Bot) resendTargetTable(c tele.Context, u *model.User) (*model.DiningTable, error) {
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
		if err != nil {
			return nil, fmt.Errorf("获取群信息失败：%w", err)
		}
		if !b.requireChatLeader(c, chat, u, "重发订单") {
			return nil, nil
		}
		t, err := b.DB.GetLatestTableByChat(chat.ID)
		if err != nil {
			return nil, fmt.Errorf("本群暂无餐桌记录。")
		}
		return t, nil
	}

	// 私聊：取该团主最近开的一桌
	tables, err := b.DB.ListTablesByLeader(u.ID, 1)
	if err != nil || len(tables) == 0 {
		return nil, fmt.Errorf("您还没有开过桌。")
	}
	return &tables[0], nil
}

// unpinTableAnnouncement clears the pinned open-table notice once the round
// is over, so the group isn't left with a stale banner.
func (b *Bot) unpinTableAnnouncement(tableID, telegramChatID int64) {
	msgID, err := b.DB.GetTablePinnedMessage(tableID)
	if err != nil || msgID == 0 {
		return
	}
	b.unpinMessage(telegramChatID, msgID)
}

// handleCancelTable ends a round regardless of how far it got.
//
//	/canceltable        本群进行中（open）的桌子，行为与之前一致
//	/canceltable 8      指定桌号，可以是任意未完成状态——常见场景是
//	                    店主根本没送餐，发现的时候桌子早已成团、发单，
//	                    甚至已经代付扣款
//
// A no-argument call keeps the original open-only behaviour so existing
// habits don't break. An explicit table ID routes through Service.CancelTable,
// which refunds first if the round was already settled.
func (b *Bot) handleCancelTable(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "取消餐桌") {
		return nil
	}

	arg := payloadOf(c)
	if arg == "" {
		t, err := b.DB.GetOpenTableByChat(chat.ID)
		if err != nil {
			return c.Reply("本群当前没有进行中的餐桌。\n" +
				"若要取消已成团/已下单/已结算的桌，请用 /canceltable 桌号。")
		}
		if err := b.DB.SetTableStatus(t.ID, model.TableCancelled, "cancelled_at"); err != nil {
			return c.Reply("取消失败：" + err.Error())
		}
		b.unpinTableAnnouncement(t.ID, c.Chat().ID)
		return c.Send(fmt.Sprintf("餐桌「%s」已取消。", t.Name))
	}

	t, err := b.resolveGroupTable(arg, chat.ID)
	if err != nil {
		return c.Reply(err.Error())
	}

	res, err := b.Svc.CancelTable(t.ID, u.ID)
	if err != nil {
		return c.Reply(err.Error())
	}
	b.unpinTableAnnouncement(t.ID, c.Chat().ID)

	if !res.Refunded {
		return c.Send(fmt.Sprintf("餐桌「%s」已取消。", res.Table.Name))
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "餐桌「%s」已取消，已退回全部扣款：\n\n", res.Table.Name)
	for _, r := range res.Refunds {
		fmt.Fprintf(&sb, "%s 退 %s，余额 %s\n", r.DisplayName, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2))
	}
	for _, r := range res.Refunds {
		member, merr := b.DB.GetUser(r.UserID)
		if merr != nil || member.TelegramChatID == 0 {
			continue
		}
		b.notify(member.TelegramChatID, fmt.Sprintf(
			"↩️ 您在餐桌「%s」的消费 %s 已退款，当前余额 %s。\n（该桌已被团主取消）",
			res.Table.Name, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2)))
	}
	return c.Send(sb.String())
}

// resolvePayableTable finds the table /paid should act on. With no argument
// it falls back to the group's sole order_sent table, unchanged from before
// explicit table IDs were supported. With an argument it looks the table up
// by ID and verifies it belongs to this group and chat — a bare table ID
// must never let a leader in one group settle a table opened in another.
func (b *Bot) resolvePayableTable(c tele.Context, chatID int64) (*model.DiningTable, error) {
	arg := payloadOf(c)
	if arg == "" {
		return nil, fmt.Errorf("用法：/paid 桌号\n例如：/paid 8\n\n用 /status 查看本群餐桌的桌号。")
	}
	return b.resolveGroupTable(arg, chatID)
}

// resolveGroupTable looks up a table by ID (given as a raw string argument)
// and verifies it belongs to chatID. Shared by every command that accepts an
// explicit table ID (/paid, /canceltable, /duplicate's source lookup uses the
// same pattern inline) — a bare table ID must never let a leader in one
// group act on a table opened in another.
func (b *Bot) resolveGroupTable(arg string, chatID int64) (*model.DiningTable, error) {
	tableID, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("「%s」不是有效的餐桌 ID，应为数字。", arg)
	}
	t, err := b.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("找不到 ID 为 %d 的餐桌。", tableID)
	}
	if t.ChatID != chatID {
		return nil, fmt.Errorf("餐桌 #%d 不属于本群。", tableID)
	}
	return t, nil
}

// resolveReopenTarget figures out which table /reopen should act on and
// which remaining fields describe the new deadline/threshold.
//
// The first field is only treated as a table ID when it parses as a plain
// integer AND at least one more field follows it (the deadline) — otherwise
// a bare "13:00" would be misread as a table ID. Without an explicit ID this
// falls back to the group's most recent table, matching the pre-existing
// behaviour so single-table groups don't need to change habits. Groups that
// have opened several tables over time (e.g. a new round B started while an
// older round A is still sitting failed/order_sent) must specify the ID:
// "most recent" is not necessarily the table the leader means to reopen.
func (b *Bot) resolveReopenTarget(fields []string, chatID int64) (*model.DiningTable, []string, error) {
	if len(fields) >= 2 {
		if _, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			t, err := b.resolveGroupTable(fields[0], chatID)
			if err != nil {
				return nil, nil, err
			}
			return t, fields[1:], nil
		}
	}
	t, err := b.DB.GetLatestTableByChat(chatID)
	if err != nil {
		return nil, nil, fmt.Errorf("本群暂无餐桌记录。")
	}
	return t, fields, nil
}

// handlePaid marks a round as paid by the organizer and settles it. The table
// number (桌号 = table ID) is required:
//
//	/paid 8     结算本群 #8 号桌（须为出餐时间 serving 状态，补餐已截止）
//
// Requiring an explicit ID keeps /paid from ever guessing: a group may have
// several tables over time (a new round opened while an older one still awaits
// payment, cancelled rounds, etc.), and /paid must only ever act on the exact
// round the leader names. Status is enforced downstream by PayAndSettle.
func (b *Bot) handlePaid(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "标记代付") {
		return nil
	}

	t, err := b.resolvePayableTable(c, chat.ID)
	if err != nil {
		return c.Reply(err.Error())
	}
	if t == nil {
		return nil // 已在 resolvePayableTable 内答复
	}

	results, err := b.Svc.PayAndSettle(t.ID)
	if err != nil {
		return c.Reply(err.Error())
	}
	if len(results) == 0 {
		return c.Reply("本桌无人下单，无需结算。")
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "💰 已代付并完成扣款\n\n餐桌：#%d %s\n\n", t.ID, t.Name)
	for _, r := range results {
		flag := ""
		if r.Overdrawn {
			flag = " ⚠️欠费"
		}
		fmt.Fprintf(&sb, "%s 扣 %s，余额 %s%s\n", r.DisplayName, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2), flag)
	}
	if link := b.privateLink("balance"); link != "" {
		sb.WriteString("\n查看自己的余额：" + link)
	} else {
		sb.WriteString("\n私聊我发送 /mybalance 查看余额。")
	}

	// nudge overdrawn members privately
	for _, r := range results {
		if !r.Overdrawn {
			continue
		}
		member, err := b.DB.GetUser(r.UserID)
		if err != nil || member.TelegramChatID == 0 {
			continue // 未与 bot 私聊过，无法主动推送
		}
		b.notify(member.TelegramChatID, fmt.Sprintf(
			"您在餐桌「%s」消费 %s，当前余额 %s（已透支）。\n\n"+
				"充值：/topup gcash 金额\n收款账号：/payto\n余额明细：/mytx",
			t.Name, r.Amount.StringFixed(2), r.NewBalance.StringFixed(2)))
	}
	return c.Send(sb.String())
}

// handleReopen puts a round back into collection, keeping every order already
// placed. Two situations call for this:
//
//   - A flopped round (failed): the group nearly reached the threshold and a
//     short extension would get it there.
//   - A round that already succeeded (succeeded/order_sent) but hasn't been
//     paid for: e.g. the shop reports an item out of stock. Members can
//     /cancel the affected dish and reorder before the leader pays.
//
// Once /paid has run (organizer_paid/settled), money has moved and this
// command refuses — that needs a refund, not a reopen.
//
//	/reopen 13:00          重开本群最近一桌，延长到 13:00，门槛不变
//	/reopen 13:00 3        同时把门槛降到 3 份
//	/reopen 8 13:00        重开指定桌号（桌号必须是数字，且排在时间之前）——
//	                       同群先后开过多桌时，"最近一桌"未必是想重开的那桌，
//	                       例如已开了新桌 B，却想重开更早流团/未代付的桌 A。
//	/reopen 8 13:00 3      指定桌号 + 新门槛
//
// The first field is only treated as a table ID when it parses as a plain
// integer AND the payload has at least two fields — otherwise "13:00" alone
// would be misread as a table ID. This keeps the no-ID form backward
// compatible with existing habits.
func (b *Bot) handleReopen(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "重开餐桌") {
		return nil
	}

	t, timeFields, err := b.resolveReopenTarget(payloadFields(c), chat.ID)
	if err != nil {
		return c.Reply(err.Error())
	}

	if !domain.CanReopen(t.Status) {
		return c.Reply(fmt.Sprintf("餐桌「%s」状态为%s，无法重开；已代付或已结算的餐桌需走退款处理。",
			t.Name, domain.StatusLabel(t.Status)))
	}

	if len(timeFields) == 0 {
		hint := fmt.Sprintf(
			"重开「%s」（#%d）并保留已有点餐。\n\n用法：/reopen [桌号] 新截止时间 [新门槛]\n"+
				"例如：/reopen 13:00\n　　　/reopen 13:00 3（同时把门槛降到 3 份）\n"+
				"　　　/reopen %d 13:00（本群多桌并存时指定桌号）\n\n"+
				"原门槛 %d 份，已点 %d 份。",
			t.Name, t.ID, t.ID, t.MinQuantity, t.TotalQuantity)
		if t.Status == model.TableOrderSent || t.Status == model.TableSupplement {
			hint += "\n\n⚠️ 该桌订单已发给店主。重开后请让成员改单，" +
				"待重新结算后务必通知店主：新订单为准，忽略之前那份。"
		}
		return c.Reply(hint)
	}

	deadline, err := parseDeadline(timeFields[0])
	if err != nil {
		return c.Reply("时间格式错误，请输入如 13:00 或 2026-08-31 13:00")
	}
	var minQty int64
	if len(timeFields) >= 2 {
		n, perr := strconv.ParseInt(timeFields[1], 10, 64)
		if perr != nil || n <= 0 {
			return c.Reply("门槛须为大于 0 的整数。")
		}
		minQty = n
	}

	res, err := b.Svc.ReopenTable(t.ID, deadline, minQty)
	if err != nil {
		return c.Reply(err.Error())
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "🔄 拼饭重开！\n\n餐桌：%s\n", res.Table.Name)
	fmt.Fprintf(&sb, "新截止：%s（%s）\n", deadline.Format("01-02 15:04"), humanizeUntil(deadline))
	fmt.Fprintf(&sb, "门槛：%d 份", res.MinQuantity)
	if minQty > 0 && minQty != t.MinQuantity {
		fmt.Fprintf(&sb, "（原 %d 份）", t.MinQuantity)
	}
	sb.WriteString("\n\n")

	if res.KeptQty > 0 {
		fmt.Fprintf(&sb, "已保留 %d 人的 %d 份点餐，无需重新点。\n", res.People, res.KeptQty)
	} else {
		sb.WriteString("目前还没有人点餐。\n")
	}
	if res.Remaining > 0 {
		fmt.Fprintf(&sb, "还差 %d 份成团，", res.Remaining)
	} else {
		sb.WriteString("✅ 已达标，")
	}
	sb.WriteString("发送 /menu 点餐、/cancel 菜名取消某道菜，/status 查看进度。")

	// order_sent/supplement 说明这桌的订单已经在店主手上，重开不会撤回那条消息
	if res.PreviousStatus == model.TableOrderSent || res.PreviousStatus == model.TableSupplement {
		sb.WriteString("\n\n⚠️ 之前的订单已发给店主。重新结算后，" +
			"请务必联系店主：以新订单为准，忽略旧订单。")
	}

	// 与开桌公告一致：重开后的公告同样是点餐入口
	announcement, err := b.TB.Send(c.Chat(), sb.String(), b.groupKeyboard())
	if err != nil {
		return err
	}
	if b.pinMessage(announcement) {
		if err := b.DB.SetTablePinnedMessage(res.Table.ID, announcement.ID); err != nil {
			logx.Warn("记录置顶消息失败", "table_id", res.Table.ID, "err", err.Error())
		}
	}
	return nil
}

// handleDuplicateTable opens a brand new table in the group and copies every
// order line from an existing one onto it, without touching the source
// table's status or history at all. This is the safe alternative to /reopen
// for a table that /reopen refuses (settled, organizer_paid, cancelled):
// reviving those risks double-charging, since their bills may already be
// paid or waived. Duplicating sidesteps that entirely by starting a clean
// round — typical use is after /refund, when a wrongfully settled table has
// been cancelled and the same orders need to run through payment again.
//
//	/duplicate 8            新桌沿用桌 #8 的门槛，截止 2 小时后
//	/duplicate 8 13:00      同时指定新截止时间
func (b *Bot) handleDuplicateTable(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "复制餐桌") {
		return nil
	}

	fields := payloadFields(c)
	if len(fields) == 0 {
		return c.Reply("用法：/duplicate 桌号 [新截止时间]\n" +
			"例如：/duplicate 8\n　　　/duplicate 8 13:00\n\n" +
			"复制该桌的全部点单到一张新桌，原桌状态和历史不受影响。\n" +
			"不指定截止时间则默认 2 小时后。")
	}
	sourceID, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐桌 ID，应为数字。", fields[0]))
	}

	src, err := b.DB.GetDiningTable(sourceID)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐桌。", sourceID))
	}
	if src.ChatID != chat.ID {
		return c.Reply(fmt.Sprintf("餐桌 #%d 不属于本群。", sourceID))
	}

	deadline := time.Now().Add(2 * time.Hour)
	if len(fields) >= 2 {
		d, err := parseDeadline(fields[1])
		if err != nil {
			return c.Reply("时间格式错误，请输入如 13:00 或 2026-08-31 13:00")
		}
		deadline = d
	}

	res, err := b.Svc.DuplicateTable(sourceID, deadline, 0)
	if err != nil {
		return c.Reply(err.Error())
	}

	restaurant, err := b.DB.GetRestaurant(res.Table.RestaurantID)
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "🍚 已复制餐桌！#%d\n\n", res.Table.ID)
	fmt.Fprintf(&sb, "餐桌：%s\n餐馆：%s\n", res.Table.Name, restaurant.Name)
	fmt.Fprintf(&sb, "拼饭门槛：%d 份\n截止时间：%s\n", res.Table.MinQuantity, deadline.Format("2006-01-02 15:04"))
	if res.KeptQty > 0 {
		fmt.Fprintf(&sb, "\n已复制 %d 人的 %d 份点单（来自桌 #%d）。\n", res.People, res.KeptQty, sourceID)
	} else {
		sb.WriteString("\n来源桌没有点单，新桌为空。\n")
	}
	sb.WriteString("发送 /menu 点餐，/status 查看进度。")

	// 源桌不再收单，旧公告若还置顶着会跟新公告一起挂在群里，容易误导成员看错桌号
	b.unpinTableAnnouncement(sourceID, c.Chat().ID)

	announcement, err := b.TB.Send(c.Chat(), sb.String(), b.groupKeyboard())
	if err != nil {
		return err
	}
	if b.pinMessage(announcement) {
		if err := b.DB.SetTablePinnedMessage(res.Table.ID, announcement.ID); err != nil {
			logx.Warn("记录置顶消息失败", "table_id", res.Table.ID, "err", err.Error())
		}
	}
	return nil
}

// handleExtendDeadline changes an in-progress round's deadline, later or
// earlier. Unlike /reopen this only applies to a table still collecting
// orders — a failed round needs /reopen instead, since that also revives it.
func (b *Bot) handleExtendDeadline(c tele.Context) error {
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
	if !b.requireChatLeader(c, chat, u, "修改截止时间") {
		return nil
	}

	t, err := b.DB.GetOpenTableByChat(chat.ID)
	if err != nil {
		return c.Reply("本群当前没有进行中的餐桌，无法修改截止时间。")
	}

	arg := payloadOf(c)
	if arg == "" {
		return c.Reply(fmt.Sprintf(
			"修改「%s」的截止时间。\n\n用法：/extend 新截止时间\n例如：/extend 13:00\n　　　/extend 2026-08-31 13:00\n\n当前截止：%s",
			t.Name, t.Deadline.Format("01-02 15:04")))
	}

	deadline, err := parseDeadline(arg)
	if err != nil {
		return c.Reply("时间格式错误，请输入如 13:00 或 2026-08-31 13:00")
	}

	fresh, err := b.Svc.ExtendDeadline(t.ID, deadline)
	if err != nil {
		return c.Reply(err.Error())
	}

	return c.Send(fmt.Sprintf("⏰ 截止时间已修改\n\n餐桌：%s\n原截止：%s\n新截止：%s（%s）",
		fresh.Name, t.Deadline.Format("01-02 15:04"),
		fresh.Deadline.Format("01-02 15:04"), humanizeUntil(fresh.Deadline)))
}

// handleStatus shows a table's state: who ordered what, how far from the
// threshold, and how long is left. Available to everyone in the group.
//
//	/status        本群进行中的桌；没有则展示最近一桌的结果
//	/status 8      指定桌号，查本群某一桌（进行中给实时进度，已结束给结果）
func (b *Bot) handleStatus(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}

	// /status 桌号：查指定桌，进行中给实时视图，已结束给结果视图
	if arg := payloadOf(c); arg != "" {
		t, err := b.resolveGroupTable(arg, chat.ID)
		if err != nil {
			return c.Reply(err.Error())
		}
		if t.Status != model.TableOpen {
			return c.Reply(b.formatFinishedTable(t))
		}
		return b.sendOpenTableStatus(c, t)
	}

	t, err := b.DB.GetOpenTableByChat(chat.ID)
	if err != nil {
		// 没有进行中的桌就退回展示最近一桌的结果
		last, lerr := b.DB.GetLatestTableByChat(chat.ID)
		if lerr != nil {
			return c.Reply("本群暂无餐桌记录。团主可发送 /opentable 开桌。")
		}
		return c.Reply(b.formatFinishedTable(last))
	}
	return b.sendOpenTableStatus(c, t)
}

// sendOpenTableStatus renders the live view of a still-collecting (open) table:
// progress toward the threshold, countdown, and the per-person / per-dish
// breakdown. It attaches the group keyboard, since reading status usually leads
// straight into ordering or editing.
func (b *Bot) sendOpenTableStatus(c tele.Context, t *model.DiningTable) error {
	items, err := b.DB.ListTableItems(t.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	dishes, persons, total, qty := domain.BuildSummary(items)

	var sb strings.Builder
	fmt.Fprintf(&sb, "【#%d %s】拼饭中\n", t.ID, t.Name)

	// 进度与倒计时是团主最关心的两个数
	remain := t.MinQuantity - qty
	if remain > 0 {
		fmt.Fprintf(&sb, "已点 %d 份 / 门槛 %d 份，还差 %d 份\n", qty, t.MinQuantity, remain)
	} else {
		fmt.Fprintf(&sb, "已点 %d 份 / 门槛 %d 份 ✅ 已达标\n", qty, t.MinQuantity)
	}
	fmt.Fprintf(&sb, "截止 %s（%s）\n", t.Deadline.Format("01-02 15:04"), humanizeUntil(t.Deadline))

	if len(persons) == 0 {
		sb.WriteString("\n还没有人点餐。\n发送 /menu 查看菜单。")
		return c.Reply(sb.String())
	}

	var dailyOpts []model.DailyMenuOption
	if has, _ := b.DB.HasDailyMenuOptions(t.RestaurantID); has {
		dailyOpts, _, _, _ = b.dailyOptions(t)
	}

	fmt.Fprintf(&sb, "\n参与 %d 人，合计 %s\n", len(persons), total.StringFixed(2))
	sb.WriteString("\n【按人】\n")
	for _, p := range persons {
		parts := make([]string, 0, len(p.Items))
		for _, it := range p.Items {
			part := fmt.Sprintf("%s×%d", it.MenuItemName, it.Quantity)
			if note := strings.TrimSpace(it.Note); note != "" {
				if len(dailyOpts) > 0 {
					part += fmt.Sprintf("（菜码：%s）", dailyNames(dailyOpts, splitDailyCodes(note)))
				} else {
					part += fmt.Sprintf("（菜码：%s）", note)
				}
			}
			parts = append(parts, part)
		}
		fmt.Fprintf(&sb, "  %s：%s = %s\n", p.DisplayName,
			strings.Join(parts, "、"), p.Total.StringFixed(2))
	}

	sb.WriteString("\n【按菜】\n")
	for _, d := range dishes {
		fmt.Fprintf(&sb, "  %s ×%d %s\n", d.Name, d.Quantity, d.Unit)
	}
	// 看完进度多半接着点餐或改单，面板跟着结果走，省得回翻公告
	return c.Send(sb.String(), b.groupKeyboard())
}

// formatFinishedTable summarises a table that is no longer accepting new
// group-buy orders. A table still within its post-order supplement window
// (see model.DiningTable.AcceptingSupplements) is the one exception —
// members can keep adding dishes via /menu until the deadline shown here.
func (b *Bot) formatFinishedTable(t *model.DiningTable) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "【#%d %s】%s\n", t.ID, t.Name, domain.StatusLabel(t.Status))

	// 份数与金额都按实时点单聚合，而不是 t.TotalQuantity 这个成团时刻写入
	// 就不再更新的快照字段——否则发单后的补餐永远不会计入这里的统计。
	items, err := b.DB.ListTableItems(t.ID)
	if err != nil {
		fmt.Fprintf(&sb, "共 %d 份 / 门槛 %d 份\n", t.TotalQuantity, t.MinQuantity)
	} else {
		_, persons, total, qty := domain.BuildSummary(items)
		fmt.Fprintf(&sb, "共 %d 份 / 门槛 %d 份\n", qty, t.MinQuantity)
		if len(persons) > 0 {
			fmt.Fprintf(&sb, "参与 %d 人，合计 %s\n", len(persons), total.StringFixed(2))
		}
	}

	switch t.Status {
	case model.TableOrderSent, model.TableServing:
		sb.WriteString("\n🍽 已下单，不再接受加点，等待团主 /paid 结算。")
	default:
		sb.WriteString("\n团主可 /opentable 开新桌。")
	}
	return sb.String()
}

// humanizeUntil renders the time left before a deadline in plain words.
func humanizeUntil(deadline time.Time) string {
	d := time.Until(deadline)
	if d <= 0 {
		return "已到时间，即将结算"
	}
	if h := int(d.Hours()); h >= 1 {
		return fmt.Sprintf("还剩 %d 小时 %d 分", h, int(d.Minutes())%60)
	}
	if m := int(d.Minutes()); m >= 1 {
		return fmt.Sprintf("还剩 %d 分钟", m)
	}
	return "不到 1 分钟"
}

func (b *Bot) handleTableBill(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	t, err := b.DB.GetLatestTableByChat(chat.ID)
	if err != nil {
		return c.Reply("本群暂无餐桌记录。")
	}
	bills, err := b.DB.ListBillsByTable(t.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(bills) == 0 {
		return c.Reply(fmt.Sprintf("餐桌「%s」尚未生成账单（发单给店主后自动生成）。", t.Name))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【%s 账单】\n\n", t.Name)
	for _, bl := range bills {
		fmt.Fprintf(&sb, "#%d %s %s - %s\n", bl.ID, bl.DisplayName, bl.Amount.StringFixed(2),
			domain.BillStatusLabel(bl.Status))
	}
	return c.Reply(sb.String())
}

func (b *Bot) handleLedTables(c tele.Context) error {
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
	tables, err := b.DB.ListTablesByLeader(u.ID, 15)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(tables) == 0 {
		return c.Reply("您还没有开过桌。")
	}
	var sb strings.Builder
	sb.WriteString("【我开过的桌】\n\n")
	for _, t := range tables {
		fmt.Fprintf(&sb, "#%d %s\n  %s | %d/%d 份\n", t.ID, t.Name,
			domain.StatusLabel(t.Status), t.TotalQuantity, t.MinQuantity)
	}
	return c.Reply(sb.String())
}
