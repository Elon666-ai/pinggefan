package bot

import (
	"fmt"
	"strconv"
	"strings"

	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

const dailyCallbackUnique = "daily"

// handleDailyCommand starts the button wizard directly.
func (b *Bot) handleDailyCommand(c tele.Context) error {
	if !requireGroup(c) {
		return nil
	}
	return b.startDailyWizard(c)
}

func (b *Bot) startDailyWizard(c tele.Context) error {
	if c.Chat() == nil || c.Chat().Type == tele.ChatPrivate {
		return c.Send("每日套餐点餐请在群里使用。")
	}
	u, err := b.currentUser(c)
	if err != nil {
		return c.Send("获取用户失败：" + err.Error())
	}
	chat, err := b.DB.GetOrCreateChat(c.Chat().ID, c.Chat().Title)
	if err != nil {
		return c.Send("获取群信息失败：" + err.Error())
	}
	t, err := b.DB.GetOpenTableByChat(chat.ID)
	if err != nil {
		return c.Send("本群当前没有开放点餐的餐桌。")
	}
	if has, _ := b.DB.HasDailyMenuOptions(t.RestaurantID); !has {
		return c.Send("当前餐桌不是每日套餐餐馆。")
	}
	s := &session{
		Kind:   sessDailyOrder,
		ChatID: c.Chat().ID,
		Data: map[string]string{
			"table_id": strconv.FormatInt(t.ID, 10),
			"qty":      "1",
		},
	}
	b.setSession(u.TelegramUserID, s)
	text, kb, err := b.dailySetView(t, s, "")
	if err != nil {
		return c.Send("加载每日菜单失败：" + err.Error())
	}
	// Always send a fresh message: the start button itself lives on a shared
	// group message, and editing it would affect everyone in the group.
	return c.Send(text, kb)
}

func (b *Bot) handleDailyCallback(c tele.Context) error {
	payload := strings.TrimSpace(c.Data())
	if payload == "start" {
		_ = c.Respond()
		return b.startDailyWizard(c)
	}
	u, err := b.currentUser(c)
	if err != nil {
		_ = c.Respond()
		return nil
	}
	s, ok := b.getSession(u.TelegramUserID)
	if !ok || s.Kind != sessDailyOrder {
		// This can happen when another group member taps someone else's
		// wizard buttons. Alert only; never edit the shared message.
		_ = c.Respond(&tele.CallbackResponse{
			Text: "这不是你的点餐面板，请先在 /menu 或 /dailyset 开始。", ShowAlert: true,
		})
		return nil
	}
	_ = c.Respond()
	if c.Chat() == nil || (s.ChatID != 0 && c.Chat().ID != s.ChatID) {
		return nil
	}
	t, err := b.DB.GetDiningTable(parseInt64(s.Data["table_id"]))
	if err != nil || t.Status != model.TableOpen {
		b.clearSession(u.TelegramUserID)
		return b.dailyEdit(c, "餐桌已不在点餐时间。", nil)
	}
	if has, _ := b.DB.HasDailyMenuOptions(t.RestaurantID); !has {
		b.clearSession(u.TelegramUserID)
		return b.dailyEdit(c, "当前餐桌不是每日套餐餐馆。", nil)
	}
	opts, weekday, meal, err := b.dailyOptions(t)
	if err != nil {
		return b.dailyEdit(c, "加载每日菜单失败："+err.Error(), nil)
	}

	warning := ""
	switch {
	case strings.HasPrefix(payload, "set:"):
		id := parseInt64(strings.TrimPrefix(payload, "set:"))
		item, ierr := b.DB.GetMenuItem(id)
		if ierr != nil || item.RestaurantID != t.RestaurantID {
			warning = "套餐不存在"
			break
		}
		if _, _, ok := domain.DailySetRequirement(item.Name); !ok {
			warning = "请选择有效套餐"
			break
		}
		s.Data["set_id"] = strconv.FormatInt(id, 10)
		s.Data["meat"] = ""
		s.Data["veg"] = ""
		s.Data["qty"] = "1"
	case strings.HasPrefix(payload, "meat:"):
		warning = b.toggleDailyCode(s, opts, "meat", strings.TrimPrefix(payload, "meat:"))
	case strings.HasPrefix(payload, "veg:"):
		warning = b.toggleDailyCode(s, opts, "veg", strings.TrimPrefix(payload, "veg:"))
	case payload == "qty:+":
		q := parseInt64(s.Data["qty"])
		if q < 20 {
			s.Data["qty"] = strconv.FormatInt(q+1, 10)
		}
	case payload == "qty:-":
		q := parseInt64(s.Data["qty"])
		if q > 1 {
			s.Data["qty"] = strconv.FormatInt(q-1, 10)
		}
	case payload == "back":
		s.Data["set_id"] = ""
		s.Data["meat"] = ""
		s.Data["veg"] = ""
		s.Data["qty"] = "1"
	case payload == "cancel":
		b.clearSession(u.TelegramUserID)
		return b.dailyEdit(c, "已取消每日套餐点餐。", nil)
	case payload == "confirm":
		return b.confirmDailyOrder(c, u.ID, s, t, opts, weekday, meal)
	}
	b.setSession(u.TelegramUserID, s)
	return b.renderDailyWizard(c, s, t, opts, weekday, meal, warning)
}

func (b *Bot) renderDailyWizard(c tele.Context, s *session, t *model.DiningTable,
	opts []model.DailyMenuOption, weekday int, meal, warning string) error {

	setID := parseInt64(s.Data["set_id"])
	if setID == 0 {
		text, kb, err := b.dailySetView(t, s, warning)
		if err != nil {
			return b.dailyEdit(c, "加载套餐失败："+err.Error(), nil)
		}
		return b.dailyEdit(c, text, kb)
	}
	item, err := b.DB.GetMenuItem(setID)
	if err != nil || item.RestaurantID != t.RestaurantID {
		s.Data["set_id"] = ""
		text, kb, verr := b.dailySetView(t, s, "套餐不存在，请重新选择")
		if verr != nil {
			return b.dailyEdit(c, "加载套餐失败："+verr.Error(), nil)
		}
		return b.dailyEdit(c, text, kb)
	}
	wantMeat, wantVeg, ok := domain.DailySetRequirement(item.Name)
	if !ok {
		s.Data["set_id"] = ""
		text, kb, verr := b.dailySetView(t, s, "套餐无效，请重新选择")
		if verr != nil {
			return b.dailyEdit(c, "加载套餐失败："+verr.Error(), nil)
		}
		return b.dailyEdit(c, text, kb)
	}
	meat := splitDailyCodes(s.Data["meat"])
	veg := splitDailyCodes(s.Data["veg"])
	qty := parseInt64(s.Data["qty"])
	if qty < 1 {
		qty = 1
	}

	var sb strings.Builder
	sb.WriteString("🍱 每日套餐点餐\n")
	fmt.Fprintf(&sb, "餐桌：#%d %s（%s %s）\n",
		t.ID, t.Name, model.MealTypeLabel(meal), weekdayLabel(weekday))
	fmt.Fprintf(&sb, "套餐：%s %s/%s\n", item.Name, item.Price.StringFixed(2), item.Unit)
	fmt.Fprintf(&sb, "荤菜：%d/%d  %s\n", len(meat), wantMeat, dailyNames(opts, meat))
	fmt.Fprintf(&sb, "素菜：%d/%d  %s\n", len(veg), wantVeg, dailyNames(opts, veg))
	fmt.Fprintf(&sb, "份数：%d\n", qty)
	if warning != "" {
		fmt.Fprintf(&sb, "\n⚠️ %s\n", warning)
	}
	sb.WriteString("\n点菜码切换选择；选够后点「确认下单」。")
	return b.dailyEdit(c, sb.String(), b.dailyDishKeyboard(opts, meat, veg, item))
}

func (b *Bot) confirmDailyOrder(c tele.Context, userID int64, s *session, t *model.DiningTable,
	opts []model.DailyMenuOption, weekday int, meal string) error {

	setID := parseInt64(s.Data["set_id"])
	if setID == 0 {
		return b.renderDailyWizard(c, s, t, opts, weekday, meal, "请先选择套餐")
	}
	item, err := b.DB.GetMenuItem(setID)
	if err != nil || item.RestaurantID != t.RestaurantID {
		return b.renderDailyWizard(c, s, t, opts, weekday, meal, "套餐不存在，请重新选择")
	}
	wantMeat, wantVeg, ok := domain.DailySetRequirement(item.Name)
	if !ok {
		return b.renderDailyWizard(c, s, t, opts, weekday, meal, "套餐无效，请重新选择")
	}
	meat := splitDailyCodes(s.Data["meat"])
	veg := splitDailyCodes(s.Data["veg"])
	if len(meat) != wantMeat || len(veg) != wantVeg {
		return b.renderDailyWizard(c, s, t, opts, weekday, meal,
			fmt.Sprintf("请选择 %d 个荤菜、%d 个素菜", wantMeat, wantVeg))
	}
	qty := parseInt64(s.Data["qty"])
	if qty < 1 {
		qty = 1
	}
	note := strings.Join(append(append([]string{}, meat...), veg...), ",")
	res, err := b.Svc.PlaceOrderWithNote(t.ID, userID, setID, qty, note)
	if err != nil {
		return b.renderDailyWizard(c, s, t, opts, weekday, meal, err.Error())
	}

	b.clearSession(userID)
	sent := b.sendOrderReceipt(userID, res.Table)
	progress := fmt.Sprintf("本桌 %d 份", res.TotalQty)
	if res.Remaining > 0 {
		progress += fmt.Sprintf("，还差 %d 份成团", res.Remaining)
	} else {
		progress += " ✅ 已达标"
	}
	text := fmt.Sprintf("✅ 每日套餐已下单\n%s ×%d\n菜码：%s\n%s",
		res.Item.Name, qty, note, progress)
	if !sent {
		text += "\n\n私聊我发送 /start，可接收点餐回执。"
	}
	logx.Info("每日套餐按钮下单",
		"table_id", t.ID, "user_id", userID, "item", res.Item.Name,
		"qty", qty, "note", note)
	return b.dailyEdit(c, text, b.groupKeyboard())
}

func (b *Bot) dailySetView(t *model.DiningTable, s *session, warning string) (string, *tele.ReplyMarkup, error) {
	sets, err := b.dailySets(t.RestaurantID)
	if err != nil {
		return "", nil, err
	}
	var sb strings.Builder
	sb.WriteString("🍱 每日套餐点餐\n")
	fmt.Fprintf(&sb, "餐桌：#%d %s（%s）\n", t.ID, t.Name, model.MealTypeLabel(t.MealType))
	sb.WriteString("请选择套餐：")
	if warning != "" {
		fmt.Fprintf(&sb, "\n\n⚠️ %s", warning)
	}
	m := &tele.ReplyMarkup{}
	rows := make([]tele.Row, 0, len(sets)+1)
	for _, set := range sets {
		rows = append(rows, m.Row(m.Data(
			fmt.Sprintf("%s %s/%s", set.Name, set.Price.StringFixed(2), set.Unit),
			dailyCallbackUnique, "set:"+strconv.FormatInt(set.ID, 10))))
	}
	rows = append(rows, m.Row(m.Data("取消", dailyCallbackUnique, "cancel")))
	m.Inline(rows...)
	return sb.String(), m, nil
}

func (b *Bot) dailyDishKeyboard(opts []model.DailyMenuOption, meat, veg []string, set *model.MenuItem) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	var rows []tele.Row
	selected := func(kind string, list []string, code string) string {
		for _, c := range list {
			if c == code {
				return "✅ "
			}
		}
		return ""
	}
	addOptions := func(kind string, list []string) {
		var row []tele.Btn
		for _, o := range opts {
			if o.Kind != kind {
				continue
			}
			label := fmt.Sprintf("%s%s %s", selected(kind, list, o.Code), o.Code, o.Name)
			row = append(row, m.Data(label, dailyCallbackUnique, kind+":"+o.Code))
			if len(row) == 2 {
				rows = append(rows, m.Row(row...))
				row = nil
			}
		}
		if len(row) > 0 {
			rows = append(rows, m.Row(row...))
		}
	}
	addOptions("meat", meat)
	addOptions("veg", veg)
	rows = append(rows, m.Row(
		m.Data("➖ 份数", dailyCallbackUnique, "qty:-"),
		m.Data("➕ 份数", dailyCallbackUnique, "qty:+"),
	))
	rows = append(rows, m.Row(
		m.Data("✅ 确认下单", dailyCallbackUnique, "confirm"),
		m.Data("取消", dailyCallbackUnique, "cancel"),
	))
	rows = append(rows, m.Row(m.Data("⬅ 重选套餐", dailyCallbackUnique, "back")))
	m.Inline(rows...)
	return m
}

func (b *Bot) dailyStartKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	m.Inline(m.Row(m.Data("🍱 每日套餐点餐", dailyCallbackUnique, "start")))
	return m
}

func (b *Bot) dailySets(restaurantID int64) ([]model.MenuItem, error) {
	items, err := b.DB.ListMenuItems(restaurantID)
	if err != nil {
		return nil, err
	}
	out := make([]model.MenuItem, 0, 3)
	for _, it := range items {
		if _, _, ok := domain.DailySetRequirement(it.Name); ok {
			out = append(out, it)
		}
	}
	return out, nil
}

func (b *Bot) dailyOptions(t *model.DiningTable) ([]model.DailyMenuOption, int, string, error) {
	weekday := int(domain.TableServeDate(t).Weekday())
	if weekday == 0 {
		weekday = 7
	}
	meal := t.MealType
	if meal == "" {
		meal = model.MealLunch
	}
	opts, err := b.DB.ListDailyMenuOptions(t.RestaurantID, weekday, meal)
	return opts, weekday, meal, err
}

func (b *Bot) toggleDailyCode(s *session, opts []model.DailyMenuOption, kind, code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	setID := parseInt64(s.Data["set_id"])
	if setID == 0 {
		return "请先选择套餐"
	}
	set, err := b.DB.GetMenuItem(setID)
	if err != nil {
		return "套餐不存在，请重新选择"
	}
	wantMeat, wantVeg, ok := domain.DailySetRequirement(set.Name)
	if !ok {
		return "套餐无效，请重新选择"
	}
	valid := false
	for _, o := range opts {
		if o.Code == code {
			if o.Kind != kind {
				return "菜码类型不符合"
			}
			valid = true
			break
		}
	}
	if !valid {
		return "该菜码不在当日菜单中"
	}
	key := "meat"
	limit := wantMeat
	if kind == "veg" {
		key = "veg"
		limit = wantVeg
	}
	codes := splitDailyCodes(s.Data[key])
	for i, c := range codes {
		if c == code {
			codes = append(codes[:i], codes[i+1:]...)
			s.Data[key] = strings.Join(codes, ",")
			return ""
		}
	}
	if len(codes) >= limit {
		label := "荤菜"
		if kind == "veg" {
			label = "素菜"
		}
		return fmt.Sprintf("最多选 %d 个%s", limit, label)
	}
	codes = append(codes, code)
	s.Data[key] = strings.Join(codes, ",")
	return ""
}

func (b *Bot) dailyEdit(c tele.Context, text string, kb *tele.ReplyMarkup) error {
	var opts []any
	if kb != nil {
		opts = append(opts, kb)
	}
	if c.Callback() != nil {
		return c.EditOrSend(text, opts...)
	}
	return c.Send(text, opts...)
}

func splitDailyCodes(csv string) []string {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil
	}
	parts := strings.Split(csv, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func dailyNames(opts []model.DailyMenuOption, codes []string) string {
	if len(codes) == 0 {
		return "未选"
	}
	byCode := map[string]string{}
	for _, o := range opts {
		byCode[o.Code] = o.Name
	}
	parts := make([]string, 0, len(codes))
	for _, c := range codes {
		if name := byCode[c]; name != "" {
			parts = append(parts, c+" "+name)
		} else {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, "、")
}

func weekdayLabel(n int) string {
	return model.WeekdayLabel(n)
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
