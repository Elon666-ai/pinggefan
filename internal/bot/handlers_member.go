package bot

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/model"
)

// handleFreeText dispatches plain messages: first to any active wizard, then
// to order-line parsing inside a group that has an open table.
func (b *Bot) handleFreeText(c tele.Context) error {
	u, err := b.currentUser(c)
	if err != nil {
		return nil
	}

	if s, ok := b.getSession(u.TelegramUserID); ok {
		switch s.Kind {
		case sessAddMenu:
			return b.handleAddMenuLine(c, s, c.Text())
		case sessTemplate:
			return b.handleTemplateStep(c, s, c.Text())
		case sessOpenTable:
			// the wizard is bound to the chat where it started
			if c.Chat() != nil && c.Chat().ID == s.ChatID {
				return b.handleOpenTableStep(c, s, c.Text())
			}
		}
	}

	// ordering only happens in groups
	if c.Chat() == nil || c.Chat().Type == tele.ChatPrivate {
		return nil
	}
	// 中文输入法可能插入全角空格，先归一化再解析
	ident, qty, ok := parseOrderLine(normalizeSpaces(c.Text()))
	if !ok {
		return nil // not an order line; stay silent to avoid noise
	}
	return b.placeOrder(c, u.ID, ident, qty, false)
}

// handleOrder is the command form of ordering, usable when group privacy mode
// prevents the bot from seeing plain "菜名 份数" messages.
func (b *Bot) handleOrder(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	ident, qty, ok := parseOrderLine(payloadOf(c))
	if !ok {
		return c.Reply("用法：/order 编号或菜名 份数\n例如：/order 1 2 或 /order 红烧肉 2")
	}
	return b.placeOrder(c, u.ID, ident, qty, true)
}

// placeOrder records an order line. verbose controls whether "no open table"
// is reported (commands should explain themselves; plain messages stay quiet
// to avoid reacting to ordinary chat).
//
// A group's ordering window is either its currently open table (normal
// collection) or, once that table has been sent to the shop, its post-order
// supplement window (see model.DiningTable.AcceptingSupplements) — the two
// never overlap, so checking the open table first and falling back to the
// supplementable one covers both without ambiguity.
func (b *Bot) placeOrder(c tele.Context, userID int64, ident string, qty int64, verbose bool) error {
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		if verbose {
			return c.Reply("获取群信息失败：" + err.Error())
		}
		return nil
	}
	if t, err := b.DB.GetOpenTableByChat(chat.ID); err == nil {
		return b.placeRegularOrder(c, t, userID, ident, qty)
	}
	if t, err := b.DB.GetSupplementableTableByChat(chat.ID, time.Now()); err == nil {
		return b.placeSupplementOrder(c, t, userID, ident, qty)
	}
	if verbose {
		return c.Reply("本群当前没有进行中的拼饭桌。团主可发送 /opentable 开桌。")
	}
	return nil
}

// placeRegularOrder handles ordering while a table is still open for
// collection — the original, unrestricted ordering path.
func (b *Bot) placeRegularOrder(c tele.Context, t *model.DiningTable, userID int64, ident string, qty int64) error {
	item, err := b.resolveMenuItem(t.RestaurantID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，发送 /menu 查看菜单。", ident))
	}

	// 下单逻辑与网站共用 Service.PlaceOrder（含建钱包、份数统计与校验）
	res, err := b.Svc.PlaceOrder(t.ID, userID, item.ID, qty)
	if err != nil {
		return c.Reply(err.Error())
	}

	// 点完立刻告知离成团还差多少，省得每个人都要问一遍
	progress := fmt.Sprintf("本桌 %d/%d 份", res.TotalQty, res.Table.MinQuantity)
	if res.Remaining > 0 {
		progress += fmt.Sprintf("，还差 %d 份", res.Remaining)
	} else {
		progress += " ✅ 已达标"
	}

	// 私聊回执：群里消息会被后续点餐刷走，成员需要一份能随时翻到的记录
	sent := b.sendOrderReceipt(userID, t)

	reply := fmt.Sprintf("✅ %s x%d（您共 %d %s）｜%s",
		res.Item.Name, qty, res.NewQty, res.Item.Unit, progress)
	// 收不到回执时给出一次性引导，让成员知道怎么开通
	if !sent {
		if link := b.privateLink("menu"); link != "" {
			reply += "\n📩 想收到点餐回执？点这里私聊我一次：" + link
		}
	}
	return c.Reply(reply)
}

// placeSupplementOrder handles ordering during a table's post-order
// supplement window — after the round has been sent to the shop but still
// within SupplementDeadlineFor. Boxed meals are rejected here (see
// Service.PlaceSupplementOrder); every accepted line is forwarded to the
// shop owner as its own flagged addition, distinct from the original order.
func (b *Bot) placeSupplementOrder(c tele.Context, t *model.DiningTable, userID int64, ident string, qty int64) error {
	item, err := b.resolveMenuItem(t.RestaurantID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，发送 /menu 查看菜单。", ident))
	}
	if item.Name == domain.ComboItemLabel {
		return c.Reply("盒饭按每日固定份量下单，补餐阶段仅可加点单点菜品。")
	}

	res, err := b.Svc.PlaceSupplementOrder(t.ID, userID, item.ID, qty)
	if err != nil {
		return c.Reply(err.Error())
	}
	if _, err := b.DB.GetOrCreateWallet(t.LeaderUserID, userID); err != nil {
		return c.Reply("创建钱包失败：" + err.Error())
	}

	var deliverWarn string
	if rst, err := b.DB.GetRestaurant(t.RestaurantID); err == nil {
		chatID := int64(0)
		if c.Chat() != nil {
			chatID = c.Chat().ID
		}
		onDelivered := func(d deliveryResult) {
			b.notifyChat(chatID, fmt.Sprintf("🍚 补餐订单重发成功：%s\n\n%s", res.ItemName, d.GroupMessage))
		}
		delivery := b.deliverOrderWithRetry(notifyKindSupplementOwner, t, rst, res.OwnerText, "", onDelivered)
		if !delivery.OwnerOK {
			deliverWarn = "\n⚠️ " + delivery.GroupMessage
			if retryableDelivery(delivery) {
				deliverWarn += "\n⏳ 补餐订单已进入持久化重试队列，送达后会通知。"
			}
		}
	}

	b.sendOrderReceipt(userID, t)

	deadlineStr := "-"
	if t.SupplementDeadline != nil {
		deadlineStr = t.SupplementDeadline.Format("01-02 15:04")
	}
	return c.Reply(fmt.Sprintf("✅ 补餐追加：%s x%d = %s\n（本桌订单已发给店主，这是补餐订单，补餐截止 %s）%s",
		res.ItemName, res.Quantity, res.LineTotal.StringFixed(2), deadlineStr, deliverWarn))
}

// sendOrderReceipt privately sends the member their complete order for this
// table. Sent after every change so the latest message always reflects the
// current state — the group message scrolls away, this one stays findable.
// Reports whether the receipt was delivered.
func (b *Bot) sendOrderReceipt(userID int64, t *model.DiningTable) bool {
	member, err := b.DB.GetUser(userID)
	if err != nil || member.TelegramChatID == 0 {
		return false // 未与 bot 私聊过，无法主动推送
	}
	items, err := b.DB.ListUserTableItems(t.ID, userID)
	if err != nil {
		return false
	}
	if len(items) == 0 {
		// 取消到一份不剩时也要告知，否则回执停留在旧内容
		b.notify(member.TelegramChatID,
			fmt.Sprintf("🍚 您在【%s】的点餐已全部取消。", t.Name))
		return true
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "🍚 您在【%s】的点餐\n\n", t.Name)

	subtotal := decimal.Zero
	for _, it := range items {
		line := it.Price.Mul(decimal.NewFromInt(it.Quantity))
		subtotal = subtotal.Add(line)
		fmt.Fprintf(&sb, "  %s ×%d %s = %s\n", it.MenuItemName, it.Quantity, it.Unit,
			line.StringFixed(2))
	}
	fmt.Fprintf(&sb, "\n小计：%s\n", subtotal.StringFixed(2))
	fmt.Fprintf(&sb, "截止：%s\n", t.Deadline.Format("01-02 15:04"))
	sb.WriteString("\n改单请在群里发送新的「编号 份数」，或 /cancel 取消。")

	b.notify(member.TelegramChatID, sb.String())
	return true
}

func (b *Bot) handleMenu(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	t, err := b.DB.GetOpenTableByChat(chat.ID)
	supplementing := false
	if err != nil {
		t, err = b.DB.GetSupplementableTableByChat(chat.ID, time.Now())
		supplementing = err == nil
	}
	if err == nil {
		r, err := b.DB.GetRestaurant(t.RestaurantID)
		if err != nil {
			return c.Reply("查询餐馆失败：" + err.Error())
		}
		items, err := b.DB.ListMenuItems(t.RestaurantID)
		if err != nil {
			return c.Reply("查询菜单失败：" + err.Error())
		}
		if supplementing {
			items = excludeCombo(items)
			_ = c.Reply(fmt.Sprintf("🍚 本桌已下单，当前为补餐窗口（截止 %s），盒饭不可再点：",
				t.SupplementDeadline.Format("01-02 15:04")))
		}
		if hasDaily, _ := b.DB.HasDailyMenuOptions(t.RestaurantID); hasDaily && !supplementing {
			if err := b.sendMenuWithHint(c, r.Name, items,
				"该餐馆为每日轮换套餐，请点下方按钮选择套餐和菜码。"); err != nil {
				return err
			}
			return c.Send("🍱 点下方按钮开始每日套餐点餐。", b.dailyStartKeyboard())
		}
		return b.sendMenu(c, r.Name, items)
	}

	// 非点餐时间也允许查看菜单：没有进行中的餐桌时，按序号/名称选择餐馆。
	restaurants, err := b.DB.ListClaimedRestaurants()
	if err != nil {
		return c.Reply("查询餐馆失败：" + err.Error())
	}
	if len(restaurants) == 0 {
		return c.Reply("本群当前没有进行中的拼饭桌，平台也暂无已认领的餐馆。")
	}
	arg := payloadOf(c)
	if arg == "" {
		if len(restaurants) == 1 {
			return b.sendReadOnlyMenu(c, &restaurants[0])
		}
		return c.Reply(formatMenuRestaurantList(restaurants))
	}
	r, ok := pickRestaurant(restaurants, arg)
	if !ok {
		return c.Reply("没有找到该餐馆。\n\n" + formatMenuRestaurantList(restaurants))
	}
	return b.sendReadOnlyMenu(c, r)
}

// sendReadOnlyMenu shows a restaurant's menu outside ordering time, without
// instructions that would suggest ordering is currently possible.
func (b *Bot) sendReadOnlyMenu(c tele.Context, r *model.Restaurant) error {
	items, err := b.DB.ListMenuItems(r.ID)
	if err != nil {
		return c.Reply("查询菜单失败：" + err.Error())
	}
	return b.sendMenuWithHint(c, r.Name, items,
		"当前没有进行中的餐桌，仅供查看菜单；团主开桌后可点餐。")
}

func formatMenuRestaurantList(restaurants []model.Restaurant) string {
	var sb strings.Builder
	sb.WriteString("本群当前没有进行中的拼饭桌，仍可查看餐馆菜单：\n\n")
	for i := range restaurants {
		fmt.Fprintf(&sb, "%d. %s\n", i+1, restaurants[i].Name)
	}
	sb.WriteString("\n发送 /menu 序号 或 /menu 餐馆名 查看菜单。开桌后才能点餐。")
	return sb.String()
}

// pickRestaurant resolves /menu's argument against the claimed-restaurant
// list. A numeric argument is a 1-based list index; otherwise the name is
// matched exactly first, then by substring.
func pickRestaurant(restaurants []model.Restaurant, arg string) (*model.Restaurant, bool) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, false
	}
	numArg := strings.TrimPrefix(arg, "#")
	if n, err := strconv.Atoi(numArg); err == nil {
		if n >= 1 && n <= len(restaurants) {
			return &restaurants[n-1], true
		}
	}
	for i := range restaurants {
		if strings.EqualFold(restaurants[i].Name, arg) {
			return &restaurants[i], true
		}
	}
	lower := strings.ToLower(arg)
	for i := range restaurants {
		if strings.Contains(strings.ToLower(restaurants[i].Name), lower) {
			return &restaurants[i], true
		}
	}
	return nil, false
}

// excludeCombo filters out the boxed-meal entry, used when showing the menu
// during a table's post-order supplement window where combos can't be added.
func excludeCombo(items []model.MenuItem) []model.MenuItem {
	out := make([]model.MenuItem, 0, len(items))
	for _, it := range items {
		if it.Name == domain.ComboItemLabel {
			continue
		}
		out = append(out, it)
	}
	return out
}

// sendMenu delivers a menu, splitting it across messages when it exceeds
// Telegram's per-message limit.
func (b *Bot) sendMenu(c tele.Context, restaurantName string, items []model.MenuItem) error {
	return b.sendMenuWithHint(c, restaurantName, items, b.orderHint())
}

// sendMenuWithHint is sendMenu with a caller-supplied footer, so read-only
// menu views don't tell members to order when no table is open.
func (b *Bot) sendMenuWithHint(c tele.Context, restaurantName string, items []model.MenuItem, hint string) error {
	if len(items) == 0 {
		return c.Reply(fmt.Sprintf("「%s」暂无菜品。", restaurantName))
	}
	pages := domain.FormatMenuPagesWithCombo(restaurantName, items, hint,
		b.comboDetailsFor(items))
	// 面板只挂在最后一页：中间页带按钮会让人以为菜单到此为止
	inGroup := c.Chat() != nil && c.Chat().Type != tele.ChatPrivate
	for i, p := range pages {
		var opts []any
		if inGroup && i == len(pages)-1 {
			opts = append(opts, b.groupKeyboard())
		}
		var err error
		if i == 0 {
			err = c.Reply(p, opts...)
		} else {
			err = c.Send(p, opts...)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// comboDetailsFor collects the dish lists behind any boxed-meal entries in the
// menu, so the menu can show what each box contains.
func (b *Bot) comboDetailsFor(items []model.MenuItem) map[string]string {
	if len(items) == 0 {
		return nil
	}
	combos, err := b.DB.ListComboMenus(items[0].RestaurantID, 1)
	if err != nil || len(combos) == 0 || len(combos[0].Days) == 0 {
		return nil
	}
	// 盒饭是单一菜单项，注解写明按日供应，不逐日列菜品
	first := combos[0].Days[0].ServeDate
	last := combos[0].Days[len(combos[0].Days)-1].ServeDate
	return map[string]string{
		domain.ComboItemLabel: fmt.Sprintf("每日搭配不同，供应 %s ~ %s，详见 /combo",
			first.Format("01-02"), last.Format("01-02")),
	}
}

// orderHint adapts the ordering instructions to whether the bot can see plain
// group messages.
func (b *Bot) orderHint() string {
	if b.TB.Me.CanReadMessages {
		return "下单：发送 \"编号 份数\" 或 \"菜名 份数\"，例如 \"1 2\""
	}
	return "下单：发送 /order 编号 份数，例如 /order 1 2"
}

func (b *Bot) handleMyTable(c tele.Context) error {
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
	t, err := b.DB.GetLatestTableByChat(chat.ID)
	if err != nil {
		return c.Reply("本群暂无餐桌记录。")
	}
	items, err := b.DB.ListUserTableItems(t.ID, u.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(items) == 0 {
		return c.Reply("您在本桌还没有点餐。")
	}

	_, persons, _, _ := domain.BuildSummary(items)
	var sb strings.Builder
	fmt.Fprintf(&sb, "【%s】您的点单：\n", t.Name)
	for _, it := range items {
		fmt.Fprintf(&sb, "  %s x%d = %s\n", it.MenuItemName, it.Quantity,
			it.Price.Mul(decimal.NewFromInt(it.Quantity)).StringFixed(2))
	}
	if len(persons) > 0 {
		fmt.Fprintf(&sb, "\n小计：%s", persons[0].Total.StringFixed(2))
	}
	return c.Reply(sb.String())
}

// handleReorder replaces a member's entire order on a table with a single
// dish/quantity, regardless of what they had before. Scoped to tables that
// have already been sent to the shop (order_sent) but not yet paid for — the
// group's ordinary "编号 份数" flow only works while a table is still open
// for collection, so once /closetable has run there's no other way for a
// member to change their mind before the leader pays.
//
//	/reorder 8 白菜 2       这桌我现在只要 2 份白菜（覆盖原有点单）
func (b *Bot) handleReorder(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	fields := payloadFields(c)
	if len(fields) < 3 {
		return c.Reply("用法：/reorder 桌号 编号或菜名 份数\n例如：/reorder 8 白菜 2\n\n" +
			"会覆盖您在该桌的全部点单，改为这一道菜。仅适用于已下单未结算的桌。")
	}
	tableID, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return c.Reply(fmt.Sprintf("「%s」不是有效的餐桌 ID，应为数字。", fields[0]))
	}
	qty, err := strconv.ParseInt(fields[len(fields)-1], 10, 64)
	if err != nil || qty <= 0 {
		return c.Reply("份数必须是大于 0 的整数。")
	}
	ident := strings.Join(fields[1:len(fields)-1], " ")

	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	t, err := b.DB.GetDiningTable(tableID)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到 ID 为 %d 的餐桌。", tableID))
	}
	if t.ChatID != chat.ID {
		return c.Reply(fmt.Sprintf("餐桌 #%d 不属于本群。", tableID))
	}

	item, err := b.resolveMenuItem(t.RestaurantID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，发送 /menu 查看菜单。", ident))
	}

	res, err := b.Svc.ReorderTable(tableID, u.ID, item.ID, qty)
	if err != nil {
		return c.Reply(err.Error())
	}

	b.sendOrderReceipt(u.ID, t)

	// 补单直接私聊团主，不走 /resend 那套向店主重发的完整流程——团主自行决定何时汇总转告店家
	if leader, err := b.DB.GetUser(t.LeaderUserID); err == nil && leader.TelegramChatID != 0 {
		b.notify(leader.TelegramChatID, fmt.Sprintf(
			"✏️ 换菜通知\n\n餐桌：%s\n成员：%s\n新点单：%s x%d = %s\n\n"+
				"该成员在此桌的其余点单已被覆盖。/resend 可查看该桌当前完整订单。",
			t.Name, u.DisplayName, res.ItemName, res.Quantity, res.LineTotal.StringFixed(2)))
	}

	return c.Reply(fmt.Sprintf("✅ 已换成 %s x%d = %s（餐桌「%s」，覆盖原点单）",
		res.ItemName, res.Quantity, res.LineTotal.StringFixed(2), t.Name))
}

func (b *Bot) handleCancelDish(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	ident := payloadOf(c)
	if ident == "" {
		return c.Reply("用法：/cancel 编号或菜名\n例如：/cancel 1 或 /cancel 红烧肉")
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Reply("获取群信息失败：" + err.Error())
	}
	t, err := b.DB.GetOpenTableByChat(chat.ID)
	if err != nil {
		t, err = b.DB.GetSupplementableTableByChat(chat.ID, time.Now())
	}
	if err != nil {
		return c.Reply("本群当前不在点餐时间：没有进行中的拼饭桌，也不在补餐窗口内，无法取消。")
	}
	item, err := b.resolveMenuItem(t.RestaurantID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」", ident))
	}
	if err := b.DB.SetTableItem(t.ID, u.ID, item.ID, 0); err != nil {
		return c.Reply("取消失败：" + err.Error())
	}
	// 同步刷新私聊回执，否则最后一条仍显示已取消的菜品
	b.sendOrderReceipt(u.ID, t)

	total, _ := b.DB.SumTableQuantity(t.ID)
	return c.Reply(fmt.Sprintf("已取消「%s」｜本桌 %d/%d 份", item.Name, total, t.MinQuantity))
}
