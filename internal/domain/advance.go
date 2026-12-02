package domain

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// AdvanceItemInput is one dish in a planned weekday lunch.
type AdvanceItemInput struct {
	MenuItemID int64
	Quantity   int64
}

// AdvanceDayInput is one weekday's planned lunch.
type AdvanceDayInput struct {
	ServeDate time.Time
	Items     []AdvanceItemInput
}

// AdvancePlanInput is a member's full weekly advance order for one group and
// restaurant. Authorize must be true: auto-placing without explicit consent is
// never allowed.
type AdvancePlanInput struct {
	UserID       int64
	ChatID       int64
	RestaurantID int64
	WeekStart    time.Time
	Authorize    bool
	Days         []AdvanceDayInput
}

// AdvanceApplyResult reports what an open-table trigger did.
type AdvanceApplyResult struct {
	Applied int
	Failed  int
	Skipped int
	Details []string
}

// dateOnly normalises a timestamp to local midnight.
func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// TableServeDate returns the lunch day a round belongs to. It falls back to the
// deadline date for historical/bot-opened rounds that predate serve_date.
func TableServeDate(t *model.DiningTable) time.Time {
	if t == nil {
		return time.Time{}
	}
	if t.ServeDate != nil {
		return dateOnly(*t.ServeDate)
	}
	return dateOnly(t.Deadline)
}

// AdvanceAvailableWeeks returns the current week's Monday, next week's Monday,
// and whether next week may be edited now. Next week opens on Friday so a
// weekend can be used to plan Monday-Friday.
func AdvanceAvailableWeeks(now time.Time) (current, next time.Time, allowNext bool) {
	current = WeekStartOf(now)
	next = current.AddDate(0, 0, 7)
	allowNext = now.Weekday() == time.Friday ||
		now.Weekday() == time.Saturday ||
		now.Weekday() == time.Sunday
	return
}

// DefaultAdvanceWeekStart is the nearest editable week: current week while it
// still has a future weekday, otherwise next week (Friday/weekend).
func DefaultAdvanceWeekStart(now time.Time) time.Time {
	current, next, allowNext := AdvanceAvailableWeeks(now)
	if hasFutureWeekday(current, dateOnly(now)) {
		return current
	}
	if allowNext {
		return next
	}
	return current
}

// AllowAdvanceWeekStart reports whether plans may be saved for weekStart.
func AllowAdvanceWeekStart(weekStart, now time.Time) bool {
	weekStart = dateOnly(weekStart)
	current, next, allowNext := AdvanceAvailableWeeks(now)
	if !weekStart.Equal(WeekStartOf(weekStart)) {
		return false
	}
	if weekStart.Equal(current) {
		return hasFutureWeekday(current, dateOnly(now))
	}
	return allowNext && weekStart.Equal(next)
}

func hasFutureWeekday(weekStart, today time.Time) bool {
	for i := 0; i < 5; i++ {
		if weekStart.AddDate(0, 0, i).After(today) {
			return true
		}
	}
	return false
}

func withinWeek(day, weekStart time.Time) bool {
	end := weekStart.AddDate(0, 0, 5)
	return !day.Before(weekStart) && day.Before(end)
}

func isWeekday(day time.Time) bool {
	w := day.Weekday()
	return w >= time.Monday && w <= time.Friday
}

// SaveAdvancePlan validates, prices, authorizes and persists one weekly plan.
// Balance is checked against the live menu price total of this plan PLUS every
// other pending advance plan under the same leader, so splitting plans across
// restaurants cannot bypass the credit check.
func (s *Service) SaveAdvancePlan(in AdvancePlanInput) (*model.AdvancePlanView, error) {
	if in.UserID == 0 || in.ChatID == 0 || in.RestaurantID == 0 {
		return nil, fmt.Errorf("参数不完整")
	}
	if !in.Authorize {
		return nil, fmt.Errorf("请先勾选授权团主自动下单")
	}

	chat, err := s.DB.GetChatByID(in.ChatID)
	if err != nil {
		return nil, fmt.Errorf("团不存在")
	}
	if chat.LeaderUserID == 0 {
		return nil, fmt.Errorf("该团还没有团主")
	}
	isMember := chat.LeaderUserID == in.UserID
	if !isMember {
		isMember, _ = s.DB.IsChatMember(in.ChatID, in.UserID)
	}
	if !isMember {
		return nil, fmt.Errorf("你不是该团成员")
	}

	now := time.Now()
	weekStart := dateOnly(in.WeekStart)
	if !AllowAdvanceWeekStart(weekStart, now) {
		return nil, fmt.Errorf("当前只能预点本周剩余午餐；周五起可预点下周")
	}

	restaurant, err := s.DB.GetRestaurant(in.RestaurantID)
	if err != nil || restaurant.OwnerUserID == 0 {
		return nil, fmt.Errorf("请选择已认领的餐馆")
	}
	if hasDaily, derr := s.DB.HasDailyMenuOptions(in.RestaurantID); derr == nil && hasDaily {
		return nil, fmt.Errorf("该餐馆需要按每日菜品选择，暂不支持提前点餐")
	}

	existing, err := s.DB.GetAdvancePlan(in.UserID, in.ChatID, in.RestaurantID, weekStart)
	if err == sql.ErrNoRows {
		existing = nil
	} else if err != nil {
		return nil, fmt.Errorf("查询已有计划失败: %w", err)
	}
	existingDays := map[string]model.AdvanceDay{}
	var existingID int64
	if existing != nil {
		existingID = existing.ID
		for _, d := range existing.Days {
			existingDays[d.ServeDate.Format("2006-01-02")] = d
		}
	}

	inputKeys := map[string]bool{}
	today := dateOnly(now)
	total := decimal.Zero
	newDays := make([]model.AdvanceDay, 0, 5)

	for _, inDay := range in.Days {
		day := dateOnly(inDay.ServeDate)
		key := day.Format("2006-01-02")
		if inputKeys[key] {
			return nil, fmt.Errorf("同一天不能重复提交")
		}
		inputKeys[key] = true

		if !isWeekday(day) {
			return nil, fmt.Errorf("只能点工作日的午餐")
		}
		if !withinWeek(day, weekStart) {
			return nil, fmt.Errorf("用餐日期不在所选周内")
		}
		if !day.After(today) {
			return nil, fmt.Errorf("只能提前点明天及以后的午餐")
		}
		if ex, ok := existingDays[key]; ok {
			switch ex.Status {
			case model.AdvanceDayApplied:
				return nil, fmt.Errorf("%s 已自动下单，不能修改；请到餐桌页调整", day.Format("01-02"))
			case model.AdvanceDayExpired:
				return nil, fmt.Errorf("%s 已过期，不能修改", day.Format("01-02"))
			}
		}

		modelDay, amount, err := s.buildAdvanceDay(inDay, restaurant.ID)
		if err != nil {
			return nil, err
		}
		total = total.Add(amount)
		newDays = append(newDays, *modelDay)
	}

	// Days the member removed from the form become skipped, so the previous
	// order isn't silently kept. Applied/expired days stay untouched.
	for key, ex := range existingDays {
		if inputKeys[key] {
			continue
		}
		if ex.Status == model.AdvanceDayApplied || ex.Status == model.AdvanceDayExpired {
			continue
		}
		if !ex.ServeDate.After(today) {
			continue
		}
		newDays = append(newDays, model.AdvanceDay{ServeDate: dateOnly(ex.ServeDate)})
	}

	otherPending, err := s.DB.SumPendingAdvanceAmount(in.UserID, chat.LeaderUserID, existingID)
	if err != nil {
		return nil, fmt.Errorf("校验余额失败: %w", err)
	}
	wallet, err := s.DB.GetOrCreateWallet(chat.LeaderUserID, in.UserID)
	if err != nil {
		return nil, fmt.Errorf("获取钱包失败: %w", err)
	}
	required := otherPending.Add(total)
	if wallet.Balance.LessThan(required) {
		if otherPending.IsPositive() {
			return nil, fmt.Errorf("余额不足：本次提前点餐需 %s，另有待落单 %s，当前可用 %s，请先充值后再保存。",
				total.StringFixed(2), otherPending.StringFixed(2), wallet.Balance.StringFixed(2))
		}
		return nil, fmt.Errorf("余额不足：本次提前点餐需 %s，当前可用 %s，请先充值后再保存。",
			total.StringFixed(2), wallet.Balance.StringFixed(2))
	}

	if _, err := s.DB.UpsertAdvanceAuthorization(in.UserID, in.ChatID, chat.LeaderUserID, in.RestaurantID); err != nil {
		return nil, fmt.Errorf("保存授权失败: %w", err)
	}

	plan := &model.AdvancePlan{
		UserID:       in.UserID,
		ChatID:       in.ChatID,
		LeaderUserID: chat.LeaderUserID,
		RestaurantID: in.RestaurantID,
		WeekStart:    weekStart,
		Status:       "active",
		Days:         newDays,
	}
	id, err := s.DB.SaveAdvancePlan(plan)
	if err != nil {
		return nil, fmt.Errorf("保存失败: %w", err)
	}

	fresh, err := s.DB.GetAdvancePlanByID(id)
	if err != nil {
		return nil, err
	}
	auth, _ := s.DB.GetAdvanceAuthorization(in.UserID, in.ChatID, in.RestaurantID)
	logx.Info("保存提前点餐",
		"plan_id", id, "user_id", in.UserID, "chat_id", in.ChatID,
		"restaurant_id", in.RestaurantID, "week_start", weekStart.Format("2006-01-02"),
		"days", len(newDays), "amount", total.StringFixed(2))
	return &model.AdvancePlanView{Plan: fresh, Authorization: auth}, nil
}

func (s *Service) buildAdvanceDay(in AdvanceDayInput, restaurantID int64) (*model.AdvanceDay, decimal.Decimal, error) {
	day := dateOnly(in.ServeDate)
	modelDay := &model.AdvanceDay{ServeDate: day}
	seen := map[int64]bool{}
	total := decimal.Zero

	for _, line := range in.Items {
		if line.MenuItemID == 0 {
			return nil, decimal.Zero, fmt.Errorf("菜品无效")
		}
		if line.Quantity <= 0 {
			return nil, decimal.Zero, fmt.Errorf("份数必须大于 0")
		}
		if seen[line.MenuItemID] {
			return nil, decimal.Zero, fmt.Errorf("同一天不能重复点同一道菜")
		}
		seen[line.MenuItemID] = true

		item, err := s.DB.GetMenuItem(line.MenuItemID)
		if err != nil {
			return nil, decimal.Zero, fmt.Errorf("菜品不存在")
		}
		if item.RestaurantID != restaurantID {
			return nil, decimal.Zero, fmt.Errorf("菜品不属于该餐馆")
		}
		if !item.IsActive {
			return nil, decimal.Zero, fmt.Errorf("菜品「%s」已下架", item.Name)
		}
		modelDay.Items = append(modelDay.Items, model.AdvanceItem{
			MenuItemID:   item.ID,
			MenuItemName: item.Name,
			Unit:         item.Unit,
			Quantity:     line.Quantity,
			UnitPrice:    item.Price,
		})
		total = total.Add(item.Price.Mul(decimal.NewFromInt(line.Quantity)))
	}
	return modelDay, total, nil
}

// CancelAdvancePlan cancels a member's own plan; days already placed stay on
// their tables.
func (s *Service) CancelAdvancePlan(planID, userID int64) error {
	ok, err := s.DB.CancelAdvancePlan(planID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("计划不存在或已取消")
	}
	logx.Info("取消提前点餐", "plan_id", planID, "user_id", userID)
	return nil
}

// ApplyAdvanceOrders is called whenever a table is opened. It places every
// matching pending plan day onto the table, one member/day at a time. Failures
// are recorded per day and never roll back the table or other members.
func (s *Service) ApplyAdvanceOrders(t *model.DiningTable) (*AdvanceApplyResult, error) {
	res := &AdvanceApplyResult{}
	if t == nil || t.Status != model.TableOpen {
		return res, nil
	}
	serveDate := TableServeDate(t)
	if serveDate.IsZero() {
		return res, nil
	}

	chat, err := s.DB.GetChatByID(t.ChatID)
	if err != nil {
		return nil, fmt.Errorf("查询团失败: %w", err)
	}
	matches, err := s.DB.ListPendingAdvanceMatches(t.ChatID, t.RestaurantID, serveDate)
	if err != nil {
		return nil, err
	}

	for i := range matches {
		m := &matches[i]
		if chat.LeaderUserID != m.Plan.LeaderUserID {
			s.failAdvance(m, "团主已变更，请重新授权")
			res.Failed++
			continue
		}
		isMember := chat.LeaderUserID == m.Plan.UserID
		if !isMember {
			isMember, _ = s.DB.IsChatMember(m.Plan.ChatID, m.Plan.UserID)
		}
		if !isMember {
			s.failAdvance(m, "已不在该团")
			res.Failed++
			continue
		}
		auth, err := s.DB.GetAdvanceAuthorization(m.Plan.UserID, m.Plan.ChatID, m.Plan.RestaurantID)
		if err != nil || auth.Status != "active" || auth.LeaderUserID != m.Plan.LeaderUserID {
			s.failAdvance(m, "授权已失效，请重新授权")
			res.Failed++
			continue
		}
		if err := s.validateAdvanceItems(m.Day.Items, m.Plan.RestaurantID); err != nil {
			s.failAdvance(m, err.Error())
			res.Failed++
			continue
		}

		pending, err := s.DB.SumPendingAdvanceAmount(m.Plan.UserID, m.Plan.LeaderUserID, 0)
		if err != nil {
			s.failAdvance(m, "余额校验失败")
			res.Failed++
			continue
		}
		wallet, err := s.DB.GetOrCreateWallet(m.Plan.LeaderUserID, m.Plan.UserID)
		if err != nil {
			s.failAdvance(m, "余额校验失败")
			res.Failed++
			continue
		}
		if wallet.Balance.LessThan(pending) {
			s.failAdvance(m, fmt.Sprintf("余额不足：待落单累计 %s，当前可用 %s",
				pending.StringFixed(2), wallet.Balance.StringFixed(2)))
			res.Failed++
			continue
		}

		ok, err := s.DB.ApplyAdvanceDay(m.Day.ID, t.ID, m.Plan.UserID, m.Day.Items)
		if err != nil {
			s.failAdvance(m, "写入餐桌失败")
			res.Failed++
			continue
		}
		if !ok {
			res.Skipped++
			continue
		}
		res.Applied++
		s.notifyAdvanceApplied(m, t)
	}

	if res.Applied > 0 {
		logx.Info("提前点餐自动落单",
			"table_id", t.ID, "table", t.Name, "applied", res.Applied,
			"failed", res.Failed, "skipped", res.Skipped)
	}
	return res, nil
}

func (s *Service) validateAdvanceItems(items []model.AdvanceItem, restaurantID int64) error {
	if len(items) == 0 {
		return fmt.Errorf("当天没有点菜")
	}
	for _, it := range items {
		menuItem, err := s.DB.GetMenuItem(it.MenuItemID)
		if err != nil {
			return fmt.Errorf("菜品不存在")
		}
		if menuItem.RestaurantID != restaurantID {
			return fmt.Errorf("菜品不属于该餐馆")
		}
		if !menuItem.IsActive {
			return fmt.Errorf("菜品「%s」已下架", menuItem.Name)
		}
	}
	return nil
}

func (s *Service) advanceItemsAmount(items []model.AdvanceItem) (decimal.Decimal, error) {
	total := decimal.Zero
	for _, it := range items {
		menuItem, err := s.DB.GetMenuItem(it.MenuItemID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("菜品不存在")
		}
		total = total.Add(menuItem.Price.Mul(decimal.NewFromInt(it.Quantity)))
	}
	return total, nil
}

func (s *Service) failAdvance(m *repo.AdvanceDayMatch, reason string) {
	if err := s.DB.MarkAdvanceDayFailed(m.Day.ID, reason); err != nil {
		logx.Error("标记提前点餐失败", "day_id", m.Day.ID, "err", err.Error())
	}
	text := fmt.Sprintf("⚠️ 提前点餐未自动下单\n日期：%s\n原因：%s\n可充值或恢复菜品后到网站重试。",
		m.Day.ServeDate.Format("2006-01-02"), reason)
	if _, err := s.DB.EnqueueInApp(m.Plan.UserID, "advance_failed", text, "advance_day", m.Day.ID); err != nil {
		logx.Warn("提前点餐失败通知写入失败", "user_id", m.Plan.UserID, "err", err.Error())
	}
}

func (s *Service) notifyAdvanceApplied(m *repo.AdvanceDayMatch, t *model.DiningTable) {
	text := fmt.Sprintf("✅ 提前点餐已自动下单\n餐桌：#%d %s\n日期：%s\n共 %d 份，预计 %s",
		t.ID, t.Name, m.Day.ServeDate.Format("2006-01-02"), m.Day.TotalQty, m.Day.TotalAmount.StringFixed(2))
	if _, err := s.DB.EnqueueInApp(m.Plan.UserID, "advance_applied", text, "table", t.ID); err != nil {
		logx.Warn("提前点餐通知写入失败", "user_id", m.Plan.UserID, "err", err.Error())
	}
}

// RetryAdvanceDay lets a member retry a failed day after topping up or after
// the shop restores a dish. It only works while a matching open table exists.
func (s *Service) RetryAdvanceDay(dayID, userID int64) error {
	plan, day, err := s.DB.GetAdvanceDayWithPlan(dayID)
	if err != nil {
		return fmt.Errorf("提前点餐不存在")
	}
	if plan.UserID != userID {
		return fmt.Errorf("无权操作该提前点餐")
	}
	if plan.Status != "active" {
		return fmt.Errorf("计划已取消")
	}
	if day.Status != model.AdvanceDayFailed {
		return fmt.Errorf("只有失败的可重试")
	}
	if !day.ServeDate.After(dateOnly(time.Now())) {
		return fmt.Errorf("用餐日期已过")
	}

	chat, err := s.DB.GetChatByID(plan.ChatID)
	if err != nil {
		return fmt.Errorf("团不存在")
	}
	if chat.LeaderUserID != plan.LeaderUserID {
		return fmt.Errorf("团主已变更，请重新授权")
	}
	auth, err := s.DB.GetAdvanceAuthorization(plan.UserID, plan.ChatID, plan.RestaurantID)
	if err != nil || auth.Status != "active" || auth.LeaderUserID != plan.LeaderUserID {
		return fmt.Errorf("授权已失效，请重新授权")
	}

	table, err := s.DB.GetOpenTableByChat(plan.ChatID)
	if err != nil || table == nil {
		return fmt.Errorf("当前没有正在拼团的餐桌，请等团主开桌后再试")
	}
	if table.RestaurantID != plan.RestaurantID {
		return fmt.Errorf("当前餐桌不是该餐馆，请等对应餐桌开桌后再试")
	}
	if !TableServeDate(table).Equal(dateOnly(day.ServeDate)) {
		return fmt.Errorf("当前餐桌不是该日期的午餐")
	}
	if err := s.validateAdvanceItems(day.Items, plan.RestaurantID); err != nil {
		return err
	}

	pending, err := s.DB.SumPendingAdvanceAmount(plan.UserID, plan.LeaderUserID, 0)
	if err != nil {
		return fmt.Errorf("余额校验失败")
	}
	dayAmount, err := s.advanceItemsAmount(day.Items)
	if err != nil {
		return err
	}
	required := pending.Add(dayAmount)
	wallet, err := s.DB.GetOrCreateWallet(plan.LeaderUserID, plan.UserID)
	if err != nil {
		return fmt.Errorf("余额校验失败")
	}
	if wallet.Balance.LessThan(required) {
		reason := fmt.Sprintf("余额不足：待落单累计 %s，当前可用 %s",
			required.StringFixed(2), wallet.Balance.StringFixed(2))
		_ = s.DB.MarkAdvanceDayFailed(day.ID, reason)
		return fmt.Errorf("%s", reason)
	}

	ok, err := s.DB.ApplyAdvanceDay(day.ID, table.ID, plan.UserID, day.Items)
	if err != nil {
		return fmt.Errorf("写入餐桌失败")
	}
	if !ok {
		return fmt.Errorf("该天已处理，无需重试")
	}
	m := &repo.AdvanceDayMatch{Plan: *plan, Day: *day}
	s.notifyAdvanceApplied(m, table)
	logx.Info("提前点餐重试成功",
		"day_id", dayID, "table_id", table.ID, "user_id", plan.UserID)
	return nil
}

// ExpireAdvanceDays marks pending days whose calendar day has passed.
func (s *Service) ExpireAdvanceDays(now time.Time) (int64, error) {
	return s.DB.ExpireAdvanceDays(now)
}
