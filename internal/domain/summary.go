package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

type DishTotal struct {
	Name     string
	Unit     string
	Price    decimal.Decimal
	Quantity int64
}

type PersonSummary struct {
	UserID      int64
	DisplayName string
	Items       []repo.TableItemDetail
	Total       decimal.Decimal
}

// BuildSummary aggregates raw table items into dish totals and per-person totals.
func BuildSummary(items []repo.TableItemDetail) (dishes []DishTotal, persons []PersonSummary,
	grandTotal decimal.Decimal, totalQty int64) {

	grandTotal = decimal.Zero
	dishMap := map[int64]*DishTotal{}
	dishOrder := []int64{}
	personMap := map[int64]*PersonSummary{}
	personOrder := []int64{}

	for _, it := range items {
		if _, ok := dishMap[it.MenuItemID]; !ok {
			dishMap[it.MenuItemID] = &DishTotal{Name: it.MenuItemName, Unit: it.Unit, Price: it.Price}
			dishOrder = append(dishOrder, it.MenuItemID)
		}
		dishMap[it.MenuItemID].Quantity += it.Quantity

		if _, ok := personMap[it.UserID]; !ok {
			personMap[it.UserID] = &PersonSummary{UserID: it.UserID, DisplayName: it.DisplayName, Total: decimal.Zero}
			personOrder = append(personOrder, it.UserID)
		}
		p := personMap[it.UserID]
		p.Items = append(p.Items, it)
		lineTotal := it.Price.Mul(decimal.NewFromInt(it.Quantity))
		p.Total = p.Total.Add(lineTotal)
		grandTotal = grandTotal.Add(lineTotal)
		totalQty += it.Quantity
	}

	for _, id := range dishOrder {
		dishes = append(dishes, *dishMap[id])
	}
	for _, id := range personOrder {
		persons = append(persons, *personMap[id])
	}
	sort.Slice(persons, func(i, j int) bool { return persons[i].DisplayName < persons[j].DisplayName })

	return dishes, persons, grandTotal, totalQty
}

// MealPeriod derives 早餐/午餐/晚餐 from the time a table is opened.
func MealPeriod(t time.Time) string {
	switch h := t.Hour(); {
	case h < 10:
		return "早餐"
	case h < 15:
		return "午餐"
	default:
		return "晚餐"
	}
}

// TableName builds the canonical table name, e.g. 2026/8/27午餐_张三.
func TableName(openedAt time.Time, leaderName string) string {
	return fmt.Sprintf("%d/%d/%d%s_%s", openedAt.Year(), int(openedAt.Month()), openedAt.Day(),
		MealPeriod(openedAt), leaderName)
}

// DefaultTableName is the pre-filled name /opentable offers when the leader
// doesn't type one, e.g. 2026-08-28午餐 — most rounds are opened the evening
// before for next day's lunch.
func DefaultTableName(openedAt time.Time) string {
	return openedAt.AddDate(0, 0, 1).Format("2006-01-02") + "午餐"
}

// DefaultSupplementCutoffMinutes is 09:00 — the default time-of-day the
// post-order supplement window closes.
const DefaultSupplementCutoffMinutes = 9 * 60

// SupplementDeadlineFor computes the cutoff for post-order supplemental
// orders: the next occurrence of cutoffMinutes (minutes since midnight) at or
// after sentAt. Rounds are typically sent to the shop the evening before
// delivery, so the default 09:00 gives members the whole morning to add dishes
// before the shop starts preparing. A cutoff already past today rolls to
// tomorrow; one later today stays today.
func SupplementDeadlineFor(sentAt time.Time, cutoffMinutes int) time.Time {
	if cutoffMinutes < 0 || cutoffMinutes >= 24*60 {
		cutoffMinutes = DefaultSupplementCutoffMinutes
	}
	day := time.Date(sentAt.Year(), sentAt.Month(), sentAt.Day(), 0, 0, 0, 0, sentAt.Location())
	cutoff := day.Add(time.Duration(cutoffMinutes) * time.Minute)
	if !cutoff.After(sentAt) {
		cutoff = cutoff.AddDate(0, 0, 1)
	}
	return cutoff
}

// FormatOrderForRestaurant renders the message sent to the shop owner. It
// deliberately omits who ordered what — the shop only needs dish totals and
// delivery logistics.
func FormatOrderForRestaurant(t *model.DiningTable, restaurantName string,
	dishes []DishTotal, grandTotal decimal.Decimal) string {

	var b strings.Builder
	fmt.Fprintf(&b, "【新订单 - %s】\n", restaurantName)
	fmt.Fprintf(&b, "餐桌：%s\n\n", t.Name)
	b.WriteString("菜品：\n")
	for _, d := range dishes {
		fmt.Fprintf(&b, "  %s x%d %s\n", d.Name, d.Quantity, d.Unit)
	}
	fmt.Fprintf(&b, "\n合计金额：%s\n\n", grandTotal.StringFixed(2))
	fmt.Fprintf(&b, "送餐地址：%s\n", orDash(t.DeliveryAddress))
	fmt.Fprintf(&b, "送餐时间：%s\n", orDash(t.DeliveryTime))
	fmt.Fprintf(&b, "联系人：%s\n", orDash(t.ContactName))
	fmt.Fprintf(&b, "联系电话：%s\n", orDash(t.ContactPhone))
	fmt.Fprintf(&b, "联系时间：%s", orDash(t.ContactTime))
	return b.String()
}

// FormatSupplementOrder renders one supplemental order line for the shop
// owner. It is deliberately a standalone short message rather than a reissue
// of the full order — the shop already has the original, this just tells
// them what one member added afterward, during the post-order supplement
// window (see SupplementDeadlineFor).
func FormatSupplementOrder(t *model.DiningTable, memberName, itemName, unit string,
	qty int64, lineTotal decimal.Decimal) string {

	var b strings.Builder
	fmt.Fprintf(&b, "【补餐追加 - 餐桌 %s】\n", t.Name)
	fmt.Fprintf(&b, "成员：%s\n", memberName)
	fmt.Fprintf(&b, "追加：%s x%d %s = %s\n", itemName, qty, unit, lineTotal.StringFixed(2))
	if t.SupplementDeadline != nil {
		fmt.Fprintf(&b, "补餐截止：%s", t.SupplementDeadline.Format("01-02 15:04"))
	}
	return b.String()
}

func FormatTableSummary(t *model.DiningTable, dishes []DishTotal, persons []PersonSummary,
	grandTotal decimal.Decimal, totalQty int64) string {

	var b strings.Builder
	fmt.Fprintf(&b, "【%s】\n状态：%s | 已点 %d 份 / 门槛 %d 份\n\n", t.Name, StatusLabel(t.Status), totalQty, t.MinQuantity)
	b.WriteString("菜品汇总：\n")
	for _, d := range dishes {
		fmt.Fprintf(&b, "  %s x%d %s = %s\n", d.Name, d.Quantity, d.Unit,
			d.Price.Mul(decimal.NewFromInt(d.Quantity)).StringFixed(2))
	}
	b.WriteString("\n个人明细：\n")
	for _, p := range persons {
		parts := make([]string, 0, len(p.Items))
		for _, it := range p.Items {
			parts = append(parts, fmt.Sprintf("%s x%d", it.MenuItemName, it.Quantity))
		}
		fmt.Fprintf(&b, "  %s: %s (共 %s)\n", p.DisplayName, strings.Join(parts, ", "), p.Total.StringFixed(2))
	}
	fmt.Fprintf(&b, "\n总计：%s", grandTotal.StringFixed(2))
	return b.String()
}

// TelegramMaxMessage is the platform's per-message character limit.
const TelegramMaxMessage = 4096

func FormatMenu(restaurantName string, items []model.MenuItem) string {
	pages := FormatMenuPages(restaurantName, items, "")
	if len(pages) == 0 {
		return fmt.Sprintf("【%s 菜单】\n(暂无菜品)", restaurantName)
	}
	return pages[0]
}

// FormatMenuPages splits a menu into messages that fit Telegram's size limit.
// A large restaurant (300+ dishes) easily exceeds it, and an oversized send
// fails outright rather than being truncated.
func FormatMenuPages(restaurantName string, items []model.MenuItem, orderHint string) []string {
	return FormatMenuPagesWithCombo(restaurantName, items, orderHint, nil)
}

// FormatMenuPagesWithCombo renders the menu, annotating pinned boxed-meal
// entries with the dishes they contain. comboDetails maps a menu item name to
// its dish list; entries without a match render as ordinary dishes.
func FormatMenuPagesWithCombo(restaurantName string, items []model.MenuItem,
	orderHint string, comboDetails map[string]string) []string {

	if len(items) == 0 {
		return nil
	}
	footer := "\n下单：发送 \"编号 份数\"，例如 \"1 2\"（盒饭与单点通用同一套编号）"
	if orderHint != "" {
		footer = "\n" + orderHint
	}
	// leave room for the header and footer on every page
	const budget = TelegramMaxMessage - 200

	var pages []string
	var b strings.Builder
	page := 1

	flush := func(last bool) {
		if b.Len() == 0 {
			return
		}
		body := b.String()
		var head string
		if last && page == 1 {
			head = fmt.Sprintf("【%s 菜单】\n", restaurantName)
		} else {
			head = fmt.Sprintf("【%s 菜单】(第 %d 页)\n", restaurantName, page)
		}
		text := head + body
		if last {
			text += footer
		}
		pages = append(pages, text)
		b.Reset()
		page++
	}

	// Boxed meals and à la carte dishes are two different things to order, so
	// mark where one ends and the other begins rather than running them into
	// a single undifferentiated list.
	const comboHeader = "━━━━━ 🍱 每日盒饭 ━━━━━\n"
	const dishHeader = "\n━━━━━ 🍲 单点菜品 ━━━━━\n"

	prevWasCombo := false
	started := false

	for i, it := range items {
		isCombo := false
		detail := ""
		if d, ok := comboDetails[it.Name]; ok && d != "" {
			isCombo, detail = true, d
		}

		var section string
		switch {
		case i == 0 && isCombo:
			section = comboHeader
		case i == 0:
			section = strings.TrimPrefix(dishHeader, "\n")
		case prevWasCombo && !isCombo:
			section = dishHeader
		case !prevWasCombo && isCombo:
			// combos appearing after dishes still get their own banner
			section = "\n" + comboHeader
		}

		line := fmt.Sprintf("%d. %s - %s/%s\n", it.Seq, it.Name, it.Price.StringFixed(2), it.Unit)
		if detail != "" {
			line += "    " + detail + "\n"
		}

		chunk := section + line
		if started && b.Len()+len(chunk) > budget {
			flush(false)
			// repeat the section banner at the top of a new page for context
			if isCombo {
				chunk = comboHeader + line
			} else {
				chunk = strings.TrimPrefix(dishHeader, "\n") + line
			}
		}
		b.WriteString(chunk)
		started = true
		prevWasCombo = isCombo
	}
	flush(true)

	// re-label a single page without the "(第 1 页)" suffix
	if len(pages) == 1 {
		pages[0] = strings.Replace(pages[0],
			fmt.Sprintf("【%s 菜单】(第 1 页)", restaurantName),
			fmt.Sprintf("【%s 菜单】", restaurantName), 1)
	}
	return pages
}

func StatusLabel(s model.TableStatus) string {
	switch s {
	case model.TableOpen:
		return "拼饭中"
	case model.TableSucceeded:
		return "拼饭成功"
	case model.TableFailed:
		return "拼饭失败(流团)"
	case model.TableOrderSent:
		return "已下单"
	case model.TableSupplement:
		return "补餐时间"
	case model.TableServing:
		return "出餐时间"
	case model.TableOrganizerPaid:
		return "团主已代付"
	case model.TableSettled:
		return "已结算"
	case model.TableCancelled:
		return "已取消"
	default:
		return string(s)
	}
}

func BillStatusLabel(s model.BillStatus) string {
	switch s {
	case model.BillUnpaid:
		return "未扣款"
	case model.BillPaid:
		return "已扣款"
	case model.BillWaived:
		return "已豁免"
	default:
		return string(s)
	}
}

func PayMethodLabel(m model.PayMethod) string {
	switch m {
	case model.PayGcash:
		return "Gcash"
	case model.PayUSDT:
		return "USDT"
	case model.PayCash:
		return "现金"
	default:
		return string(m)
	}
}

func TxTypeLabel(t model.TxType) string {
	switch t {
	case model.TxTopup:
		return "充值"
	case model.TxConsume:
		return "消费"
	case model.TxRefund:
		return "退款"
	case model.TxAdjust:
		return "调整"
	default:
		return string(t)
	}
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
