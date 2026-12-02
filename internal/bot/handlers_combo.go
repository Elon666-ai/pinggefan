package bot

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/model"
)

// handleCombo shows the boxed-meal menu for the week. In a group it uses the
// open table's restaurant; in private chat, the owner's own restaurant.
func (b *Bot) handleCombo(c tele.Context) error {
	restaurantID, ok := b.resolveComboRestaurant(c)
	if !ok {
		return nil
	}

	// 参数可指定周次：/combo 下周
	arg := payloadOf(c)
	base := time.Now()
	if strings.Contains(arg, "下周") || strings.EqualFold(arg, "next") {
		base = base.AddDate(0, 0, 7)
	}
	weekStart := domain.WeekStartOf(base)

	m, err := b.DB.GetComboMenuByWeek(restaurantID, weekStart)
	if err == sql.ErrNoRows {
		return c.Reply(fmt.Sprintf("%s 那周暂无盒饭菜单。\n店主可用 /importcombo 录入。",
			weekStart.Format("2006-01-02")))
	}
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if m.Days, err = b.DB.ListComboDays(m.ID); err != nil {
		return c.Reply("查询失败：" + err.Error())
	}

	msg := domain.FormatComboMenu(m)
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		if b.groupHasOpenTable(c) {
			msg += "\n\n下单：/orderbox 周二 2（份数可省略，默 1）"
		} else {
			msg += "\n\n当前没有进行中的餐桌，仅供查看；团主开桌后可 /orderbox 下单。"
		}
	}
	return c.Reply(msg)
}

// handleTodayCombo shows just today's boxed meal, the common case at lunchtime.
func (b *Bot) handleTodayCombo(c tele.Context) error {
	restaurantID, ok := b.resolveComboRestaurant(c)
	if !ok {
		return nil
	}
	now := time.Now()
	m, day, err := b.DB.GetActiveComboForDate(restaurantID, now)
	if err == sql.ErrNoRows {
		return c.Reply(fmt.Sprintf("今天（%s）没有盒饭供应。\n查看整周：/combo",
			now.Format("2006-01-02")))
	}
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	return c.Reply(domain.FormatComboDay(m, day))
}

// resolveComboRestaurant picks which restaurant's combos to show.
func (b *Bot) resolveComboRestaurant(c tele.Context) (int64, bool) {
	if c.Chat() != nil && c.Chat().Type != tele.ChatPrivate {
		chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
		if err != nil {
			_ = c.Reply("获取群信息失败：" + err.Error())
			return 0, false
		}
		t, err := b.DB.GetOpenTableByChat(chat.ID)
		if err == nil {
			return t.RestaurantID, true
		}
		// 非点餐时间仍可查看盒饭：优先沿用本群最近一桌的餐馆。
		if last, lerr := b.DB.GetLatestTableByChat(chat.ID); lerr == nil {
			return last.RestaurantID, true
		}
		// 从未开过桌时，只有平台唯一一家餐馆能确定展示哪一家。
		list, lerr := b.DB.ListClaimedRestaurants()
		if lerr == nil && len(list) == 1 {
			return list[0].ID, true
		}
		_ = c.Reply("本群当前没有进行中的餐桌。可发送 /menu 查看餐馆名单和菜单；开桌后再查看盒饭。")
		return 0, false
	}

	// 私聊：店主看自己的店
	u, err := b.currentUser(c)
	if err != nil {
		_ = c.Reply("获取用户失败：" + err.Error())
		return 0, false
	}
	if r, err := b.DB.GetRestaurantByOwner(u.ID); err == nil {
		return r.ID, true
	}
	// 非店主则取平台唯一已认领餐馆，避免多余提问
	list, err := b.DB.ListClaimedRestaurants()
	if err != nil || len(list) == 0 {
		_ = c.Reply("平台暂无已认领的餐馆。")
		return 0, false
	}
	if len(list) > 1 {
		_ = c.Reply("平台有多家餐馆，请在群里查看对应餐桌的盒饭。")
		return 0, false
	}
	return list[0].ID, true
}

// groupHasOpenTable reports whether the group currently has a table still
// collecting orders, so read-only menus can avoid ordering instructions.
func (b *Bot) groupHasOpenTable(c tele.Context) bool {
	if c.Chat() == nil || c.Chat().Type == tele.ChatPrivate {
		return false
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return false
	}
	_, err = b.DB.GetOpenTableByChat(chat.ID)
	return err == nil
}

// handleOrderBox orders a boxed meal for a given weekday.
func (b *Bot) handleOrderBox(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	fields := payloadFields(c)
	if len(fields) == 0 {
		return c.Reply("用法：/orderbox 星期 [份数]\n例如：/orderbox 周二 2\n\n查看菜单：/combo")
	}

	weekday, ok := parseWeekday(fields[0])
	if !ok {
		return c.Reply(fmt.Sprintf("「%s」不是有效的星期，请用 周一…周日。", fields[0]))
	}
	qty := int64(1)
	if len(fields) >= 2 {
		n, err := parsePositiveInt(fields[1])
		if err != nil {
			return c.Reply(fmt.Sprintf("「%s」不是有效的份数。", fields[1]))
		}
		qty = n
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
		return c.Reply("本群当前没有进行中的餐桌，团主可发送 /opentable 开桌。")
	}

	// 找到该餐桌所处周次中对应星期的盒饭
	weekStart := domain.WeekStartOf(t.Deadline)
	m, err := b.DB.GetComboMenuByWeek(t.RestaurantID, weekStart)
	if err == sql.ErrNoRows {
		return c.Reply("本周暂无盒饭菜单，店主可用 /importcombo 录入。")
	}
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	days, err := b.DB.ListComboDays(m.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	var target *model.ComboDay
	for i := range days {
		if days[i].Weekday == weekday {
			target = &days[i]
			break
		}
	}
	if target == nil {
		return c.Reply(fmt.Sprintf("%s 没有盒饭供应。\n查看可订日期：/combo",
			model.WeekdayLabel(weekday)))
	}

	// 盒饭在菜单中是单一条目，与 /menu 展示保持一致
	itemName := domain.ComboItemLabel
	item, err := b.DB.FindMenuItemByExactName(t.RestaurantID, itemName)
	if err != nil {
		// 尚未同步到菜单时按需补建，避免下单被阻塞
		if _, err := b.Svc.SyncComboToMenu(m.ID); err != nil {
			return c.Reply("下单失败：" + err.Error())
		}
		if item, err = b.DB.FindMenuItemByExactName(t.RestaurantID, itemName); err != nil {
			return c.Reply("下单失败：" + err.Error())
		}
	}

	newQty, err := b.DB.UpsertTableItem(t.ID, u.ID, item.ID, qty)
	if err != nil {
		return c.Reply("下单失败：" + err.Error())
	}
	if _, err := b.DB.GetOrCreateWallet(t.LeaderUserID, u.ID); err != nil {
		return c.Reply("创建钱包失败：" + err.Error())
	}
	total, _ := b.DB.SumTableQuantity(t.ID)

	// 与普通点餐一致，私聊一份完整回执
	b.sendOrderReceipt(u.ID, t)

	return c.Reply(fmt.Sprintf("✅ %s x%d（您共 %d 份）\n%s\n\n本桌 %d/%d 份",
		itemName, qty, newQty, target.Dishes, total, t.MinQuantity))
}

// handleSyncCombo republishes the week's boxed meals into the regular menu,
// for use after the combo itself changes.
func (b *Bot) handleSyncCombo(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Reply("获取用户失败：" + err.Error())
	}
	isAdmin := b.Cfg.IsAdmin(u.TelegramUserID)
	r, ownErr := b.DB.GetRestaurantByOwner(u.ID)
	if ownErr != nil && !isAdmin {
		return c.Reply("仅店主或管理员可执行此操作。")
	}

	restaurantID := int64(0)
	if ownErr == nil {
		restaurantID = r.ID
	} else {
		list, err := b.DB.ListClaimedRestaurants()
		if err != nil || len(list) == 0 {
			return c.Reply("平台暂无已认领的餐馆。")
		}
		restaurantID = list[0].ID
	}

	combos, err := b.DB.ListComboMenus(restaurantID, 1)
	if err != nil || len(combos) == 0 {
		return c.Reply("暂无盒饭菜单可同步。")
	}
	n, err := b.Svc.SyncComboToMenu(combos[0].ID)
	if err != nil {
		return c.Reply("同步失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("✅ 已将「%s」的 %d 天盒饭同步到菜单开头。\n发送 /menu 查看。",
		combos[0].Name, n))
}

func parseWeekday(s string) (int, bool) {
	names := map[string]int{
		"周一": 1, "周二": 2, "周三": 3, "周四": 4, "周五": 5, "周六": 6, "周日": 7,
		"星期一": 1, "星期二": 2, "星期三": 3, "星期四": 4, "星期五": 5, "星期六": 6, "星期日": 7,
		"1": 1, "2": 2, "3": 3, "4": 4, "5": 5, "6": 6, "7": 7,
	}
	n, ok := names[strings.TrimSpace(s)]
	return n, ok
}

func parsePositiveInt(s string) (int64, error) {
	var n int64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, fmt.Errorf("必须大于 0")
	}
	return n, nil
}
