package bot

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/model"
)

// ownerRestaurant resolves the restaurant the caller owns, replying with the
// reason when they don't own one.
func (b *Bot) ownerRestaurant(c tele.Context) (*model.Restaurant, bool) {
	u, err := b.currentUser(c)
	if err != nil {
		_ = c.Reply("获取用户失败：" + err.Error())
		return nil, false
	}
	r, err := b.DB.GetRestaurantByOwner(u.ID)
	if err != nil {
		_ = c.Reply("您还没有认领任何餐馆。请向管理员索取认领链接。")
		return nil, false
	}
	return r, true
}

// resolveOwnMenuItem finds one of the owner's dishes by seq or name, including
// ones currently removed from the menu.
func (b *Bot) resolveOwnMenuItem(restaurantID int64, ident string) (*model.MenuItem, error) {
	if seq, err := strconv.ParseInt(ident, 10, 64); err == nil {
		if item, err := b.DB.GetMenuItemBySeqAny(restaurantID, seq); err == nil {
			return item, nil
		}
	}
	return b.DB.FindMenuItemByName(restaurantID, ident)
}

// handleSetPrice changes just the price, the most common menu edit.
func (b *Bot) handleSetPrice(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}

	fields := payloadFields(c)
	if len(fields) < 2 {
		return c.Reply("用法：/setprice 编号或菜名 新价格\n例如：/setprice 1 260\n　　　/setprice 红烧肉 260\n\n用 /mymenu 查看编号")
	}
	priceStr := fields[len(fields)-1]
	ident := strings.Join(fields[:len(fields)-1], " ")

	price, err := decimal.NewFromString(priceStr)
	if err != nil || price.IsNegative() {
		return c.Reply(fmt.Sprintf("「%s」不是有效价格。", priceStr))
	}
	item, err := b.resolveOwnMenuItem(r.ID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，用 /mymenu 查看菜单。", ident))
	}

	old := item.Price
	if err := b.DB.UpdateMenuItemPrice(item.ID, price); err != nil {
		return c.Reply("修改失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("✅ %d. %s\n价格：%s → %s%s",
		item.Seq, item.Name, old.StringFixed(2), price.StringFixed(2),
		b.openTableWarning(r.ID)))
}

// openTableWarning alerts the owner when a price change lands mid-round.
// Bills are settled against the live menu price, so members who already
// ordered will be charged the new amount.
func (b *Bot) openTableWarning(restaurantID int64) string {
	n, err := b.DB.CountOpenTablesByRestaurant(restaurantID)
	if err != nil || n == 0 {
		return ""
	}
	return fmt.Sprintf("\n\n⚠️ 当前有 %d 桌正在拼饭中，结算按最新价格计算，"+
		"已点餐的成员将按改后价格付款。", n)
}

// handleEditItem rewrites a dish's name, price and unit in one go.
func (b *Bot) handleEditItem(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}

	// 用 | 分隔，菜名本身可能含空格
	raw := payloadOf(c)
	if raw == "" {
		return c.Reply("用法：/edititem 编号 | 新菜名 | 新价格 | 新单位\n例如：/edititem 1 | 香芹炒牛肉 | 260 | 份\n\n单位可省略，默认沿用原值")
	}
	parts := strings.Split(strings.ReplaceAll(raw, "｜", "|"), "|")
	if len(parts) < 3 {
		return c.Reply("格式错误，至少需要 3 段：\n/edititem 编号 | 新菜名 | 新价格 [| 新单位]")
	}

	ident := strings.TrimSpace(parts[0])
	name := strings.TrimSpace(parts[1])
	priceStr := strings.TrimSpace(parts[2])

	item, err := b.resolveOwnMenuItem(r.ID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，用 /mymenu 查看编号。", ident))
	}
	if name == "" {
		return c.Reply("菜名不能为空。")
	}
	price, err := decimal.NewFromString(priceStr)
	if err != nil || price.IsNegative() {
		return c.Reply(fmt.Sprintf("「%s」不是有效价格。", priceStr))
	}
	unit := item.Unit
	if len(parts) >= 4 && strings.TrimSpace(parts[3]) != "" {
		unit = strings.TrimSpace(parts[3])
	}

	oldDesc := fmt.Sprintf("%s - %s/%s", item.Name, item.Price.StringFixed(2), item.Unit)
	if err := b.DB.UpdateMenuItem(item.ID, name, price, unit); err != nil {
		return c.Reply("修改失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("✅ 编号 %d 已修改\n原：%s\n新：%s - %s/%s%s",
		item.Seq, oldDesc, name, price.StringFixed(2), unit,
		b.openTableWarning(r.ID)))
}

// handleRemoveItem hides a dish from the menu. It is never deleted, because
// historical orders and bills still reference it.
func (b *Bot) handleRemoveItem(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}
	ident := payloadOf(c)
	if ident == "" {
		return c.Reply("用法：/removeitem 编号或菜名\n例如：/removeitem 1\n\n下架后不再显示，历史订单不受影响；可用 /restoreitem 恢复")
	}
	item, err := b.resolveOwnMenuItem(r.ID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」，用 /mymenu 查看编号。", ident))
	}
	if !item.IsActive {
		return c.Reply(fmt.Sprintf("「%s」已经是下架状态。", item.Name))
	}
	if err := b.DB.DeactivateMenuItem(item.ID); err != nil {
		return c.Reply("下架失败：" + err.Error())
	}
	msg := fmt.Sprintf("✅ 已下架 %d. %s\n\n恢复：/restoreitem %d", item.Seq, item.Name, item.Seq)
	if n, err := b.DB.CountOpenTablesByRestaurant(r.ID); err == nil && n > 0 {
		msg += fmt.Sprintf("\n\n⚠️ 当前有 %d 桌正在拼饭中。已点此菜的成员仍会正常结算，"+
			"但其他人无法再点。", n)
	}
	return c.Reply(msg)
}

func (b *Bot) handleRestoreItem(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}
	ident := payloadOf(c)
	if ident == "" {
		return c.Reply("用法：/restoreitem 编号或菜名\n例如：/restoreitem 1\n\n用 /removed 查看已下架的菜品")
	}
	item, err := b.resolveOwnMenuItem(r.ID, ident)
	if err != nil {
		return c.Reply(fmt.Sprintf("找不到菜品「%s」。", ident))
	}
	if item.IsActive {
		return c.Reply(fmt.Sprintf("「%s」当前就在售，无需恢复。", item.Name))
	}
	if err := b.DB.ReactivateMenuItem(item.ID); err != nil {
		return c.Reply("恢复失败：" + err.Error())
	}
	return c.Reply(fmt.Sprintf("✅ 已恢复 %d. %s - %s/%s",
		item.Seq, item.Name, item.Price.StringFixed(2), item.Unit))
}

func (b *Bot) handleRemovedItems(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}
	items, err := b.DB.ListInactiveMenuItems(r.ID)
	if err != nil {
		return c.Reply("查询失败：" + err.Error())
	}
	if len(items) == 0 {
		return c.Reply("没有已下架的菜品。")
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【%s 已下架菜品】\n", r.Name)
	for _, it := range items {
		fmt.Fprintf(&sb, "%d. %s - %s/%s\n", it.Seq, it.Name, it.Price.StringFixed(2), it.Unit)
	}
	sb.WriteString("\n恢复：/restoreitem 编号")
	return c.Reply(sb.String())
}

// handleMenuHelp lists the menu management commands in one place.
func (b *Bot) handleMenuHelp(c tele.Context) error {
	if !b.requirePrivate(c) {
		return nil
	}
	r, ok := b.ownerRestaurant(c)
	if !ok {
		return nil
	}
	items, _ := b.DB.ListMenuItems(r.ID)
	inactive, _ := b.DB.ListInactiveMenuItems(r.ID)

	return c.Reply(strings.Join([]string{
		fmt.Sprintf("【%s 菜单管理】", r.Name),
		fmt.Sprintf("在售 %d 道，已下架 %d 道", len(items), len(inactive)),
		"",
		"查看",
		"  /mymenu     查看在售菜单",
		"  /removed    查看已下架菜品",
		"",
		"新增",
		"  /addmenu    进入连续录入模式",
		"              每行：菜名 价格 [单位]",
		"              录完发送 /done",
		"",
		"修改",
		"  /setprice 编号 新价格",
		"              例：/setprice 1 260",
		"  /edititem 编号 | 新菜名 | 新价格 | 新单位",
		"              例：/edititem 1 | 香芹炒牛肉 | 260 | 份",
		"",
		"下架 / 恢复",
		"  /removeitem 编号     下架（历史订单不受影响）",
		"  /restoreitem 编号    恢复上架",
		"",
		"提示：编号即 /mymenu 里显示的序号，也可直接用菜名。",
	}, "\n"))
}
