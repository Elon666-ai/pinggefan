package domain

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

type Service struct {
	DB *repo.DB
}

func NewService(db *repo.DB) *Service {
	return &Service{DB: db}
}

// CloseResult describes the outcome of a group-buy deadline evaluation.
type CloseResult struct {
	Table      *model.DiningTable
	Restaurant *model.Restaurant
	Succeeded  bool
	TotalQty   int64
	GrandTotal decimal.Decimal
	Dishes     []DishTotal
	Persons    []PersonSummary
	OrderText  string
	FreeRice   int
}

// EvaluateTable is the automatic deadline judgement: the round succeeds only
// if it reaches its minimum quantity, otherwise it flops (failed). It updates
// status accordingly and — on success — records the restaurant order. It does
// not send any Telegram message; callers handle notification.
func (s *Service) EvaluateTable(t *model.DiningTable) (*CloseResult, error) {
	return s.closeTable(t, false)
}

// CloseTableManually ends a still-collecting round on the leader's explicit
// command (/closetable, or the console "停止点餐"). A deliberate close always
// counts as 成团下单 as long as at least one dish was ordered — the minimum
// quantity only gates the automatic deadline sweep, never a manual close. An
// empty table (nobody ordered) is refused so no blank order reaches the shop.
func (s *Service) CloseTableManually(t *model.DiningTable) (*CloseResult, error) {
	return s.closeTable(t, true)
}

// closeTable is the shared core behind EvaluateTable and CloseTableManually.
// force=true marks a deliberate leader close (threshold ignored); force=false
// is the deadline judgement (threshold enforced).
func (s *Service) closeTable(t *model.DiningTable, force bool) (*CloseResult, error) {
	if t.Status != model.TableOpen {
		return nil, fmt.Errorf("餐桌当前状态为 %s，无法执行拼饭判定", StatusLabel(t.Status))
	}

	items, err := s.DB.ListTableItems(t.ID)
	if err != nil {
		return nil, err
	}
	dishes, persons, grandTotal, totalQty := BuildSummary(items)

	// 主动结算但无人点单：拒绝，避免给店家发一张空订单，桌子保持 open 状态
	if force && totalQty == 0 {
		return nil, fmt.Errorf("本桌还没有人点单，无法结算下单。")
	}

	restaurant, err := s.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return nil, err
	}

	if err := s.DB.SetTableTotalQuantity(t.ID, totalQty); err != nil {
		return nil, err
	}
	t.TotalQuantity = totalQty

	// 到点判定按门槛决定成团/流团；主动结算只要有人点单即成团（0 份已在上面挡掉）
	succeeded := totalQty >= t.MinQuantity
	if force {
		succeeded = true
	}
	result := &CloseResult{
		Table:      t,
		Restaurant: restaurant,
		TotalQty:   totalQty,
		GrandTotal: grandTotal,
		Dishes:     dishes,
		Persons:    persons,
		Succeeded:  succeeded,
		FreeRice:   FreeRiceCount(restaurant, dishes),
	}

	if !result.Succeeded {
		if err := s.DB.SetTableStatus(t.ID, model.TableFailed, "closed_at"); err != nil {
			return nil, err
		}
		t.Status = model.TableFailed
		logx.Info("拼饭流团",
			"table_id", t.ID, "table", t.Name,
			"qty", totalQty, "min_qty", t.MinQuantity)
		return result, nil
	}

	if err := s.DB.SetTableStatus(t.ID, model.TableSucceeded, "closed_at"); err != nil {
		return nil, err
	}
	t.Status = model.TableSucceeded

	result.OrderText = s.formatOrderForRestaurant(t, restaurant, items, dishes, grandTotal)
	orderID, err := s.DB.CreateRestaurantOrder(t.ID, restaurant.ID, result.OrderText, grandTotal)
	if err != nil {
		return nil, err
	}
	logx.Info("拼饭成团",
		"table_id", t.ID, "table", t.Name,
		"restaurant", restaurant.Name, "order_id", orderID,
		"qty", totalQty, "min_qty", t.MinQuantity,
		"amount", grandTotal.StringFixed(2), "people", len(persons))
	return result, nil
}

// reopenableStatuses are the round states /reopen may resurrect from. Once
// money has moved (organizer_paid, settled) reopening must not be offered —
// that needs a separate refund/adjustment path, not a re-run of collection.
// Cancelled rounds are deliberately excluded too: the leader ended those on
// purpose, and reviving one silently would undo that decision.
var reopenableStatuses = map[model.TableStatus]bool{
	model.TableFailed:     true,
	model.TableSucceeded:  true,
	model.TableOrderSent:  true,
	model.TableSupplement: true,
}

// CanReopen reports whether a round in this status may be reopened.
func CanReopen(status model.TableStatus) bool {
	return reopenableStatuses[status]
}

// ReopenResult reports what a reopened round starts out with.
type ReopenResult struct {
	Table       *model.DiningTable
	KeptItems   int   // 保留的点单条数
	KeptQty     int64 // 已点份数
	People      int
	MinQuantity int64
	Remaining   int64 // 距新门槛还差多少

	// PreviousStatus lets the caller warn the leader when the round had
	// already reached the shop (order_sent): reopening doesn't retract that
	// message, so the leader needs to tell the shop the new order supersedes it.
	PreviousStatus model.TableStatus
}

// ReopenTable puts a round that hasn't been paid for back into collection.
// Existing order lines are preserved — members who already ordered don't need
// to order again, which is the whole point of reopening rather than starting
// fresh. Typical uses: a flopped round (failed) trying again with more time,
// or a successful round (succeeded/order_sent) where the shop turns out to be
// out of stock on something and members need to adjust before payment.
//
// minQuantity of 0 keeps the original threshold; pass a lower value to make the
// round easier to fill.
func (s *Service) ReopenTable(tableID int64, deadline time.Time, minQuantity int64) (*ReopenResult, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if !CanReopen(t.Status) {
		return nil, fmt.Errorf("当前状态为 %s，无法重开；已代付或已结算的餐桌需走退款处理，而非重开",
			StatusLabel(t.Status))
	}
	if !deadline.After(time.Now()) {
		return nil, fmt.Errorf("新的截止时间必须晚于当前时间")
	}
	if minQuantity <= 0 {
		minQuantity = t.MinQuantity
	}

	previousStatus := t.Status
	ok, err := s.DB.ReopenTable(tableID, deadline, minQuantity)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 状态在读取与更新之间被改动，重新取一次给出准确提示
		if fresh, ferr := s.DB.GetDiningTable(tableID); ferr == nil {
			return nil, fmt.Errorf("重开失败，餐桌当前状态：%s", StatusLabel(fresh.Status))
		}
		return nil, fmt.Errorf("重开失败")
	}

	// 回到收单阶段，之前按旧订单生成的应收账单先清掉；重新发单时会按新点单重建。
	if err := s.DB.DeleteUnpaidBillsByTable(tableID); err != nil {
		logx.Error("清空应收账单失败", "table_id", tableID, "err", err.Error())
	}

	items, err := s.DB.ListTableItems(tableID)
	if err != nil {
		return nil, err
	}
	_, persons, _, qty := BuildSummary(items)

	fresh, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, err
	}
	res := &ReopenResult{
		Table:          fresh,
		KeptItems:      len(items),
		KeptQty:        qty,
		People:         len(persons),
		MinQuantity:    minQuantity,
		PreviousStatus: previousStatus,
	}
	if r := minQuantity - qty; r > 0 {
		res.Remaining = r
	}

	logx.Info("重开餐桌",
		"table_id", tableID, "table", t.Name, "previous_status", previousStatus,
		"deadline", deadline.Format(time.RFC3339),
		"min_qty", minQuantity, "kept_qty", qty, "people", len(persons))
	return res, nil
}

// DuplicateResult reports what a duplicated table starts out with.
type DuplicateResult struct {
	Source    *model.DiningTable
	Table     *model.DiningTable
	KeptItems int   // 复制的点单条数
	KeptQty   int64 // 复制的份数
	People    int
}

// DuplicateTable opens a brand new table in the same group and copies every
// order line from an existing table onto it. Unlike ReopenTable this never
// touches the source table — its status and history stay exactly as they
// were, which matters when the source is settled or cancelled (e.g. a table
// that was refunded after a wrongful /paid): reopening a cancelled round
// would need to resurrect bills already marked waived, risking a double
// charge. Duplicating sidesteps that by starting a clean new round instead.
//
// deadline must be in the future; minQuantity of 0 keeps the source table's
// threshold.
func (s *Service) DuplicateTable(sourceTableID int64, deadline time.Time, minQuantity int64) (*DuplicateResult, error) {
	src, err := s.DB.GetDiningTable(sourceTableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if !deadline.After(time.Now()) {
		return nil, fmt.Errorf("新的截止时间必须晚于当前时间")
	}
	if minQuantity <= 0 {
		minQuantity = src.MinQuantity
	}

	restaurant, err := s.DB.GetRestaurant(src.RestaurantID)
	if err != nil {
		return nil, fmt.Errorf("查询餐馆失败: %w", err)
	}

	leader, err := s.DB.GetUser(src.LeaderUserID)
	if err != nil {
		return nil, fmt.Errorf("查询团主失败: %w", err)
	}

	newTable := &model.DiningTable{
		Name:            TableName(time.Now(), leader.DisplayName),
		ChatID:          src.ChatID,
		LeaderUserID:    src.LeaderUserID,
		RestaurantID:    src.RestaurantID,
		MinQuantity:     minQuantity,
		Deadline:        deadline,
		MealType:        src.MealType,
		DeliveryAddress: src.DeliveryAddress,
		DeliveryTime:    src.DeliveryTime,
		ContactName:     src.ContactName,
		ContactPhone:    src.ContactPhone,
		ContactTime:     src.ContactTime,
	}
	newTableID, err := s.DB.CreateDiningTable(newTable)
	if err != nil {
		return nil, fmt.Errorf("开桌失败: %w", err)
	}

	if _, err := s.DB.CopyTableItems(sourceTableID, newTableID); err != nil {
		return nil, fmt.Errorf("复制点单失败: %w", err)
	}

	items, err := s.DB.ListTableItems(newTableID)
	if err != nil {
		return nil, err
	}
	_, persons, _, qty := BuildSummary(items)

	fresh, err := s.DB.GetDiningTable(newTableID)
	if err != nil {
		return nil, err
	}

	logx.Info("复制餐桌",
		"source_table_id", sourceTableID, "new_table_id", newTableID,
		"restaurant", restaurant.Name, "min_qty", minQuantity,
		"kept_qty", qty, "people", len(persons))

	return &DuplicateResult{
		Source:    src,
		Table:     fresh,
		KeptItems: len(items),
		KeptQty:   qty,
		People:    len(persons),
	}, nil
}

// ReorderResult reports the state of a member's order after /reorder.
type ReorderResult struct {
	Table     *model.DiningTable
	ItemName  string
	Unit      string
	Quantity  int64
	LineTotal decimal.Decimal
}

// ReorderTable replaces a single member's entire order on a table with one
// dish/quantity, regardless of what they had ordered before. Scoped to
// order_sent specifically: the round has already been sent to the shop but
// no money has moved yet, so a change here only affects what /paid will
// later charge — it refreshes the member's unpaid 应收账单 and writes no
// wallet transaction. Once the round reaches organizer_paid/settled this must
// be refused; by then a bill may already be charged.
func (s *Service) ReorderTable(tableID, userID, menuItemID, qty int64) (*ReorderResult, error) {
	if qty <= 0 {
		return nil, fmt.Errorf("份数必须大于 0")
	}

	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if t.Status != model.TableOrderSent && t.Status != model.TableSupplement {
		return nil, fmt.Errorf("只有补餐时间内（未出餐）的餐桌可以换菜，当前状态：%s", StatusLabel(t.Status))
	}
	if has, _ := s.DB.HasDailyMenuOptions(t.RestaurantID); has {
		return nil, fmt.Errorf("该餐馆需按每日菜码点餐，不支持换菜")
	}

	item, err := s.DB.GetMenuItem(menuItemID)
	if err != nil {
		return nil, fmt.Errorf("菜品不存在")
	}
	if item.RestaurantID != t.RestaurantID {
		return nil, fmt.Errorf("该菜品不属于本桌所在的餐馆")
	}
	if err := s.ensureCanOrder(t.LeaderUserID, userID); err != nil {
		return nil, err
	}

	if err := s.DB.ReplaceUserTableItems(tableID, userID, menuItemID, qty); err != nil {
		return nil, fmt.Errorf("换菜失败: %w", err)
	}

	// 订单已发给店主，快照就此定格；不重新生成的话 /resend 永远发出换菜前的旧内容
	restaurant, err := s.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return nil, fmt.Errorf("查询餐馆失败: %w", err)
	}
	items, err := s.DB.ListTableItems(tableID)
	if err != nil {
		return nil, err
	}
	dishes, _, grandTotal, _ := BuildSummary(items)
	orderText := s.formatOrderForRestaurant(t, restaurant, items, dishes, grandTotal)
	if _, err := s.DB.CreateRestaurantOrder(tableID, t.RestaurantID, orderText, grandTotal); err != nil {
		return nil, fmt.Errorf("更新订单快照失败: %w", err)
	}
	if err := s.syncBills(tableID); err != nil {
		logx.Error("更新应收账单失败", "table_id", tableID, "err", err.Error())
	}

	logx.Info("换菜",
		"table_id", tableID, "table", t.Name, "user_id", userID,
		"menu_item_id", menuItemID, "item", item.Name, "qty", qty)

	return &ReorderResult{
		Table:     t,
		ItemName:  item.Name,
		Unit:      item.Unit,
		Quantity:  qty,
		LineTotal: item.Price.Mul(decimal.NewFromInt(qty)),
	}, nil
}

// ExtendDeadline changes an in-progress round's deadline, later or earlier.
// Orders and the threshold are untouched — this only buys or trims time.
func (s *Service) ExtendDeadline(tableID int64, deadline time.Time) (*model.DiningTable, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if t.Status != model.TableOpen {
		return nil, fmt.Errorf("只有进行中的餐桌可以修改截止时间，当前状态：%s", StatusLabel(t.Status))
	}
	if !deadline.After(time.Now()) {
		return nil, fmt.Errorf("新的截止时间必须晚于当前时间")
	}

	ok, err := s.DB.ExtendDeadline(tableID, deadline)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 状态在读取与更新之间被改动（例如刚好到点自动结算），给出准确提示
		if fresh, ferr := s.DB.GetDiningTable(tableID); ferr == nil {
			return nil, fmt.Errorf("修改失败，餐桌当前状态：%s", StatusLabel(fresh.Status))
		}
		return nil, fmt.Errorf("修改失败")
	}

	fresh, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, err
	}
	logx.Info("修改餐桌截止时间",
		"table_id", tableID, "table", t.Name,
		"old_deadline", t.Deadline.Format(time.RFC3339),
		"new_deadline", deadline.Format(time.RFC3339))
	return fresh, nil
}

// MarkOrderSent flags that the order message reached the shop owner and
// opens the post-order supplement window (see SupplementDeadlineFor):
// members may keep adding dishes — boxed meals excluded — until then. It also
// generates the per-member 应收账单 (unpaid), so the leader can see what will
// be collected before /paid actually charges anyone.
func (s *Service) MarkOrderSent(tableID int64) error {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return err
	}
	now := time.Now()
	if err := s.DB.MarkOrderSent(tableID, SupplementDeadlineFor(now, t.SupplementCutoffMinutes)); err != nil {
		return err
	}
	// 账单仅供团主查看，生成失败不回滚发单；/paid 结算时会按实时点单重建。
	if err := s.syncBills(tableID); err != nil {
		logx.Error("生成应收账单失败", "table_id", tableID, "err", err.Error())
	}
	return nil
}

// MarkOrderSentIfSucceeded is the idempotent variant used by the notification
// outbox hook: it only transitions succeeded -> order_sent, so a duplicate
// delivery (inline success plus a lingering outbox row) can't reopen the
// supplement window. Reports whether it actually transitioned.
func (s *Service) MarkOrderSentIfSucceeded(tableID int64) (bool, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return false, err
	}
	now := time.Now()
	ok, err := s.DB.MarkOrderSentIfSucceeded(tableID, SupplementDeadlineFor(now, t.SupplementCutoffMinutes))
	if err != nil || !ok {
		return ok, err
	}
	// 账单生成失败不回滚发单：状态已推进，/paid 结算时仍会按实时点单重建账单。
	if err := s.syncBills(tableID); err != nil {
		logx.Error("生成应收账单失败", "table_id", tableID, "err", err.Error())
	}
	return true, nil
}

// syncBills keeps a table's unpaid 应收账单 in step with its live order lines:
// one unpaid bill per person, amount = their current total. Paid/waived bills
// are never touched, so re-running this after a charge is harmless. Only
// applies once the order has reached the shop (已下单/补餐时间/出餐时间) — before
// that there is nothing to collect.
func (s *Service) syncBills(tableID int64) error {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return err
	}
	switch t.Status {
	case model.TableOrderSent, model.TableSupplement, model.TableServing:
	default:
		return nil
	}
	items, err := s.DB.ListTableItems(tableID)
	if err != nil {
		return err
	}
	_, persons, _, _ := BuildSummary(items)

	// 先清空未扣款账单再按当前点单重建：删掉退单后不再参与的人，刷新补餐后
	// 变动的金额，避免出现对不上实时点单的应收。
	if err := s.DB.DeleteUnpaidBillsByTable(tableID); err != nil {
		return err
	}
	for _, p := range persons {
		if _, err := s.DB.CreateBill(tableID, p.UserID, p.Total); err != nil {
			return fmt.Errorf("生成账单失败: %w", err)
		}
	}
	return nil
}

// BackfillOrderSentBills gives already-sent rounds their 应收账单 after an
// upgrade: rounds sent to the shop before bill generation existed have none,
// so the leader console showed 0. Idempotent — tables that already carry bills
// are left untouched, and only the live, not-yet-charged state is considered.
func (s *Service) BackfillOrderSentBills() error {
	tables, err := s.DB.ListTablesByStatus(
		model.TableOrderSent, model.TableSupplement, model.TableServing)
	if err != nil {
		return err
	}
	fixed := 0
	for _, t := range tables {
		bills, err := s.DB.ListBillsByTable(t.ID)
		if err != nil {
			logx.Error("回填应收账单前查询失败", "table_id", t.ID, "err", err.Error())
			continue
		}
		if len(bills) > 0 {
			continue
		}
		if err := s.syncBills(t.ID); err != nil {
			logx.Error("回填应收账单失败", "table_id", t.ID, "err", err.Error())
			continue
		}
		fixed++
	}
	if fixed > 0 {
		logx.Info("已回填应收账单", "tables", fixed)
	}
	return nil
}

// OpenTableInput describes a new group-buy round. Shared by the bot wizard and
// (later) the website, so validation lives in one place.
type OpenTableInput struct {
	ChatID       int64
	LeaderUserID int64
	RestaurantID int64
	Name         string
	MinQuantity  int64
	Deadline     time.Time
	// ServeDate is the lunch day this round belongs to. Zero falls back to the
	// deadline date, which covers bot-opened rounds.
	ServeDate time.Time
	// MealType is lunch/dinner for restaurants with a rotating daily menu.
	MealType string

	DeliveryAddress string
	DeliveryTime    string
	ContactName     string
	ContactPhone    string
	ContactTime     string

	// SupplementCutoffMinutes is the time-of-day (minutes since midnight) at
	// which this table's post-order supplement window closes. 0 means the
	// default 09:00; a negative or >=24h value is rejected.
	SupplementCutoffMinutes int

	// AllowMultipleOpen relaxes the "one open table per group" rule. Left
	// false, opening a second table while one is still collecting is refused.
	AllowMultipleOpen bool
}

// OpenTable creates a new round. It performs the validation the bot wizard and
// the website both need: restaurant must exist and be claimed, the deadline
// must be in the future, and (unless AllowMultipleOpen) the group must not
// already have a table still collecting orders.
func (s *Service) OpenTable(in OpenTableInput) (*model.DiningTable, error) {
	if in.Deadline.Before(time.Now()) {
		return nil, fmt.Errorf("截止时间不能早于当前时间")
	}
	if in.MinQuantity < 0 {
		return nil, fmt.Errorf("最少份数不能为负数")
	}

	restaurant, err := s.DB.GetRestaurant(in.RestaurantID)
	if err != nil {
		return nil, fmt.Errorf("查询餐馆失败: %w", err)
	}
	if restaurant.OwnerUserID == 0 {
		return nil, fmt.Errorf("餐馆「%s」尚未被认领", restaurant.Name)
	}

	if !in.AllowMultipleOpen {
		if existing, err := s.DB.GetOpenTableByChat(in.ChatID); err == nil && existing != nil {
			return nil, fmt.Errorf("本群已有进行中的餐桌「%s」", existing.Name)
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = DefaultTableName(time.Now())
	}

	cutoff := in.SupplementCutoffMinutes
	if cutoff == 0 {
		cutoff = DefaultSupplementCutoffMinutes
	}
	if cutoff < 0 || cutoff >= 24*60 {
		return nil, fmt.Errorf("补餐截止时间无效")
	}

	serveDate := in.ServeDate
	if serveDate.IsZero() {
		serveDate = in.Deadline
	}
	serveDate = dateOnly(serveDate)

	meal := strings.TrimSpace(in.MealType)
	switch meal {
	case model.MealLunch, model.MealDinner:
	case "":
		meal = model.MealLunch
		if strings.Contains(name, "晚") {
			meal = model.MealDinner
		}
	default:
		return nil, fmt.Errorf("餐别无效")
	}

	t := &model.DiningTable{
		Name:                    name,
		ChatID:                  in.ChatID,
		LeaderUserID:            in.LeaderUserID,
		RestaurantID:            restaurant.ID,
		MinQuantity:             in.MinQuantity,
		Deadline:                in.Deadline,
		ServeDate:               &serveDate,
		MealType:                meal,
		DeliveryAddress:         in.DeliveryAddress,
		DeliveryTime:            in.DeliveryTime,
		ContactName:             in.ContactName,
		ContactPhone:            in.ContactPhone,
		ContactTime:             in.ContactTime,
		SupplementCutoffMinutes: cutoff,
	}
	id, err := s.DB.CreateDiningTable(t)
	if err != nil {
		return nil, fmt.Errorf("开桌失败: %w", err)
	}

	fresh, err := s.DB.GetDiningTable(id)
	if err != nil {
		return nil, err
	}
	// 开桌即触发提前点餐落单；失败只记录并逐天标记，不影响开桌本身。
	if _, err := s.ApplyAdvanceOrders(fresh); err != nil {
		logx.Error("提前点餐自动落单失败", "table_id", id, "err", err.Error())
	}
	logx.Info("开桌",
		"table_id", id, "table", fresh.Name, "chat_id", in.ChatID,
		"leader_id", in.LeaderUserID, "restaurant", restaurant.Name,
		"min_qty", in.MinQuantity, "deadline", in.Deadline.Format(time.RFC3339),
		"serve_date", serveDate.Format("2006-01-02"))
	return fresh, nil
}

// formatOrderForRestaurant builds the shop-facing order text and appends the
// complimentary rice line for restaurants that gift rice.
func (s *Service) formatOrderForRestaurant(t *model.DiningTable, restaurant *model.Restaurant,
	items []repo.TableItemDetail, dishes []DishTotal, grandTotal decimal.Decimal) string {
	text := FormatOrderForRestaurant(t, restaurant.Name, dishes, grandTotal)
	if n := FreeRiceCount(restaurant, dishes); n > 0 {
		text += fmt.Sprintf("\n\n赠送米饭：%d 份", n)
	}
	if has, err := s.DB.HasDailyMenuOptions(restaurant.ID); err == nil && has {
		text += FormatDailySelections(items)
	}
	return text
}

// PlaceOrderResult reports the state after a member orders a dish on an open
// table.
type PlaceOrderResult struct {
	Table     *model.DiningTable
	Item      *model.MenuItem
	NewQty    int64 // 该成员这道菜的累计份数
	TotalQty  int64 // 本桌总份数
	Remaining int64 // 距门槛还差多少，已达标为 0
}

// ensureChatMember records a successful diner as a group member. Ordering is
// itself the joining action; the leader does not need to approve it.
func (s *Service) ensureChatMember(leaderUserID, chatID, userID int64) {
	if userID == 0 || chatID == 0 {
		return
	}
	role := "member"
	if leaderUserID == userID {
		role = "leader"
	}
	if err := s.DB.AddChatMember(chatID, userID, role); err != nil {
		logx.Warn("记录团成员失败", "chat_id", chatID, "user_id", userID, "err", err.Error())
		return
	}
	if err := s.DB.ApprovePendingJoinRequest(chatID, userID, leaderUserID); err != nil {
		logx.Warn("清理待审批入团申请失败", "chat_id", chatID, "user_id", userID, "err", err.Error())
	}
}

// ensureCanOrder blocks members whose wallet is already in debt, creating the
// wallet on first use (a brand-new member starts at 0, allowed). There is no
// overdraft allowance for group dining.
func (s *Service) ensureCanOrder(leaderUserID, userID int64) error {
	wallet, err := s.DB.GetOrCreateWallet(leaderUserID, userID)
	if err != nil {
		return fmt.Errorf("创建钱包失败: %w", err)
	}
	if wallet.Balance.IsNegative() {
		return fmt.Errorf("余额不足：当前已欠费 %s，请先充值后再点餐。",
			wallet.Balance.Abs().StringFixed(2))
	}
	return nil
}

// PlaceOrder records an order line on a still-collecting (open) table. Shared
// by the bot and the website so both validate identically: the table must be
// open and the dish must belong to the table's restaurant. It also makes sure
// the member has a wallet under the table's leader and is not in debt.
func (s *Service) PlaceOrder(tableID, userID, menuItemID, qty int64) (*PlaceOrderResult, error) {
	return s.PlaceOrderWithNote(tableID, userID, menuItemID, qty, "")
}

// PlaceOrderWithNote records an order line with an optional note. Restaurants
// with a rotating daily menu require the note to contain valid dish codes.
func (s *Service) PlaceOrderWithNote(tableID, userID, menuItemID, qty int64, note string) (*PlaceOrderResult, error) {
	if qty <= 0 {
		return nil, fmt.Errorf("份数必须大于 0")
	}
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if t.Status != model.TableOpen {
		return nil, fmt.Errorf("餐桌当前状态为 %s，不可点餐", StatusLabel(t.Status))
	}
	item, err := s.DB.GetMenuItem(menuItemID)
	if err != nil {
		return nil, fmt.Errorf("菜品不存在")
	}
	if item.RestaurantID != t.RestaurantID {
		return nil, fmt.Errorf("该菜品不属于本桌所在的餐馆")
	}
	if err := s.ensureCanOrder(t.LeaderUserID, userID); err != nil {
		return nil, err
	}

	note = strings.TrimSpace(note)
	hasDaily, derr := s.DB.HasDailyMenuOptions(t.RestaurantID)
	if derr != nil {
		return nil, fmt.Errorf("查询每日菜单失败: %w", derr)
	}
	if hasDaily {
		normalized, err := s.validateDailySelection(t, item, note)
		if err != nil {
			return nil, err
		}
		note = normalized
	}

	newQty, err := s.DB.UpsertTableItemWithNote(tableID, userID, menuItemID, qty, note)
	if err != nil {
		return nil, fmt.Errorf("下单失败: %w", err)
	}
	// 成功点餐即视为加入该团，无须团主审批。
	s.ensureChatMember(t.LeaderUserID, t.ChatID, userID)
	total, err := s.DB.SumTableQuantity(tableID)
	if err != nil {
		total = 0
	}

	res := &PlaceOrderResult{Table: t, Item: item, NewQty: newQty, TotalQty: total}
	if r := t.MinQuantity - total; r > 0 {
		res.Remaining = r
	}
	logx.Info("点餐",
		"table_id", tableID, "user_id", userID, "menu_item_id", menuItemID,
		"item", item.Name, "qty", qty, "note", note, "new_qty", newQty, "total_qty", total)
	return res, nil
}

// validateDailySelection checks and normalizes dish codes for a daily-menu
// restaurant. The set item name determines the required meat/veg counts.
func (s *Service) validateDailySelection(t *model.DiningTable, item *model.MenuItem, note string) (string, error) {
	if strings.TrimSpace(note) == "" {
		return "", fmt.Errorf("该餐馆请到网站点餐并选择每日菜品菜码")
	}
	weekday := int(TableServeDate(t).Weekday())
	if weekday == 0 {
		weekday = 7
	}
	meal := t.MealType
	if meal == "" {
		meal = model.MealLunch
	}
	options, err := s.DB.ListDailyMenuOptions(t.RestaurantID, weekday, meal)
	if err != nil {
		return "", err
	}
	if len(options) == 0 {
		return "", fmt.Errorf("该餐桌日期没有可用的每日菜单")
	}
	byCode := map[string]model.DailyMenuOption{}
	for _, o := range options {
		byCode[strings.ToUpper(o.Code)] = o
	}

	replacer := strings.NewReplacer("，", ",", "、", ",", " ", ",", "　", ",")
	parts := strings.Split(replacer.Replace(strings.ToUpper(note)), ",")
	codes := make([]string, 0, len(parts))
	seen := map[string]bool{}
	meat, veg := 0, 0
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		opt, ok := byCode[p]
		if !ok {
			return "", fmt.Errorf("菜码「%s」不在当日菜单中", p)
		}
		seen[p] = true
		codes = append(codes, p)
		if opt.Kind == "meat" {
			meat++
		} else {
			veg++
		}
	}
	if len(codes) == 0 {
		return "", fmt.Errorf("请选择每日菜品菜码，例如：A,C,D")
	}

	wantMeat, wantVeg, ok := DailySetRequirement(item.Name)
	if !ok {
		return "", fmt.Errorf("该餐馆需要选择套餐规格（两荤一素/两荤两素/三荤一素）")
	}
	if meat != wantMeat || veg != wantVeg {
		return "", fmt.Errorf("%s需要选择 %d 个荤菜、%d 个素菜", item.Name, wantMeat, wantVeg)
	}
	return strings.Join(codes, ","), nil
}

// CancelOrderItem removes one dish from a member's order on a table, allowed
// while the table is collecting orders or within its supplement window.
func (s *Service) CancelOrderItem(tableID, userID, menuItemID int64) error {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return fmt.Errorf("餐桌不存在")
	}
	accepting := t.AcceptingSupplements(time.Now())
	if t.Status != model.TableOpen && !accepting {
		return fmt.Errorf("餐桌当前状态为 %s，不可取消点单", StatusLabel(t.Status))
	}
	if err := s.DB.SetTableItem(tableID, userID, menuItemID, 0); err != nil {
		return err
	}
	if accepting {
		if err := s.syncBills(tableID); err != nil {
			logx.Error("更新应收账单失败", "table_id", tableID, "err", err.Error())
		}
	}
	return nil
}

// SupplementOrderResult reports one accepted post-order supplemental line.
type SupplementOrderResult struct {
	Table     *model.DiningTable
	ItemName  string
	Unit      string
	Quantity  int64
	LineTotal decimal.Decimal
	OrderText string // 仅补餐那一行，用于群/成员回执
	OwnerText string // 发给店主的：更新后的完整订单 + 一行补餐说明
}

// PlaceSupplementOrder records one dish a member adds after the round has
// already been sent to the shop, during its post-order supplement window
// (see SupplementDeadlineFor). Boxed meals are excluded: the shop preps
// those as one fixed daily batch and can't add to it after the fact. Each
// accepted line raises its own restaurant_orders entry flagged as a
// supplement, so the shop's message thread and /resend both show it as an
// addition rather than silently folding it into the original order.
func (s *Service) PlaceSupplementOrder(tableID, userID, menuItemID, qty int64) (*SupplementOrderResult, error) {
	if qty <= 0 {
		return nil, fmt.Errorf("份数必须大于 0")
	}
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if !t.AcceptingSupplements(time.Now()) {
		return nil, fmt.Errorf("餐桌「%s」当前不接受补餐", t.Name)
	}

	item, err := s.DB.GetMenuItem(menuItemID)
	if err != nil {
		return nil, fmt.Errorf("菜品不存在")
	}
	if item.RestaurantID != t.RestaurantID {
		return nil, fmt.Errorf("该菜品不属于本桌所在的餐馆")
	}
	if item.Name == ComboItemLabel {
		return nil, fmt.Errorf("盒饭不支持补餐追加，仅可加点单点菜品")
	}
	if err := s.ensureCanOrder(t.LeaderUserID, userID); err != nil {
		return nil, err
	}

	newQty, err := s.DB.UpsertTableItem(tableID, userID, menuItemID, qty)
	if err != nil {
		return nil, fmt.Errorf("下单失败: %w", err)
	}
	s.ensureChatMember(t.LeaderUserID, t.ChatID, userID)

	// dining_tables.total_quantity 是成团判定时写入的快照，补餐追加的份数
	// 不会自动反映进去——/status 和团主后台都直接读这个字段，不刷新的话
	// 补餐永远不计入统计，即便个人明细和金额（都是实时聚合 table_items）早已算上。
	totalQty, err := s.DB.SumTableQuantity(tableID)
	if err != nil {
		return nil, fmt.Errorf("统计份数失败: %w", err)
	}
	if err := s.DB.SetTableTotalQuantity(tableID, totalQty); err != nil {
		return nil, fmt.Errorf("更新份数统计失败: %w", err)
	}
	t.TotalQuantity = totalQty

	member, err := s.DB.GetUser(userID)
	if err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}
	lineTotal := item.Price.Mul(decimal.NewFromInt(qty))
	orderText := FormatSupplementOrder(t, member.DisplayName, item.Name, item.Unit, qty, lineTotal)
	if _, err := s.DB.CreateSupplementOrder(tableID, t.RestaurantID, orderText, lineTotal); err != nil {
		return nil, fmt.Errorf("记录补餐订单失败: %w", err)
	}
	if err := s.syncBills(tableID); err != nil {
		logx.Error("更新应收账单失败", "table_id", tableID, "err", err.Error())
	}

	// 发给店主的不是单独一行追加，而是「更新后的完整订单 + 一行补餐说明」，
	// 让店主直接照最新整单备餐，不用自己把追加加回原单。
	ownerText := orderText
	if items, ierr := s.DB.ListTableItems(tableID); ierr == nil {
		if rst, rerr := s.DB.GetRestaurant(t.RestaurantID); rerr == nil {
			dishes, _, grandTotal, _ := BuildSummary(items)
			full := s.formatOrderForRestaurant(t, rst, items, dishes, grandTotal)
			full = strings.Replace(full, "【新订单 - ", "【补餐后完整订单 - ", 1)
			ownerText = fmt.Sprintf("📝 本次为补餐追加：%s 加了 %s x%d %s\n\n%s",
				member.DisplayName, item.Name, qty, item.Unit, full)
		}
	}

	logx.Info("补餐下单",
		"table_id", tableID, "table", t.Name, "user_id", userID, "user", member.DisplayName,
		"menu_item_id", menuItemID, "item", item.Name, "qty", qty, "new_total_qty", newQty)

	return &SupplementOrderResult{
		Table:     t,
		ItemName:  item.Name,
		Unit:      item.Unit,
		Quantity:  qty,
		LineTotal: lineTotal,
		OrderText: orderText,
		OwnerText: ownerText,
	}, nil
}

// ResendOrder rebuilds a table's order text from its current items and delivery
// info and returns it, refreshing the stored snapshot so /resend and history
// stay in sync. Used when the leader fixes the delivery address after the order
// was already dispatched — the original snapshot is frozen and would otherwise
// keep the (empty) address from the moment it was generated.
func (s *Service) ResendOrder(tableID int64) (*model.DiningTable, string, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, "", fmt.Errorf("餐桌不存在")
	}
	switch t.Status {
	case model.TableOrderSent, model.TableSupplement, model.TableServing, model.TableSettled:
	default:
		return nil, "", fmt.Errorf("餐桌当前状态为 %s，无法重发订单", StatusLabel(t.Status))
	}
	items, err := s.DB.ListTableItems(tableID)
	if err != nil {
		return nil, "", err
	}
	dishes, _, grandTotal, _ := BuildSummary(items)
	restaurant, err := s.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return nil, "", fmt.Errorf("查询餐馆失败: %w", err)
	}
	text := s.formatOrderForRestaurant(t, restaurant, items, dishes, grandTotal)
	if err := s.DB.UpdateLatestOrderText(tableID, text); err != nil {
		logx.Warn("刷新订单快照失败", "table_id", tableID, "err", err.Error())
	}
	logx.Info("重发订单", "table_id", tableID, "table", t.Name)
	return t, text, nil
}

// BillResult is a per-member settlement outcome.
type BillResult struct {
	UserID      int64
	DisplayName string
	Amount      decimal.Decimal
	NewBalance  decimal.Decimal
	Overdrawn   bool
}

// PayAndSettle marks a round as paid by the organizer and immediately settles
// it. The serving -> organizer_paid transition is atomic and conditional
// (MarkOrganizerPaid only succeeds once the round reached 出餐时间), so /paid
// can never be pointed at the wrong table by a caller mistake: a table still
// collecting supplements, one that was never sent to the restaurant, or one
// from an unrelated round simply gets rejected here instead of being charged.
func (s *Service) PayAndSettle(tableID int64) ([]BillResult, error) {
	ok, err := s.DB.MarkOrganizerPaid(tableID)
	if err != nil {
		return nil, err
	}
	if !ok {
		fresh, ferr := s.DB.GetDiningTable(tableID)
		if ferr != nil {
			return nil, fmt.Errorf("标记代付失败")
		}
		return nil, fmt.Errorf("只有已下单/出餐时间的餐桌可以 /paid，当前状态：%s", StatusLabel(fresh.Status))
	}

	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, err
	}
	return s.SettleTable(t)
}

// SettleTable refreshes each member's 应收账单 to their current order total and
// deducts it from their wallet under the table's leader. Overdraft is allowed:
// balances may go negative, so every bill settles in one pass.
func (s *Service) SettleTable(t *model.DiningTable) ([]BillResult, error) {
	if t.Status != model.TableOrderSent && t.Status != model.TableServing && t.Status != model.TableOrganizerPaid {
		return nil, fmt.Errorf("餐桌当前状态为 %s，需先下单后才能结算", StatusLabel(t.Status))
	}

	items, err := s.DB.ListTableItems(t.ID)
	if err != nil {
		return nil, err
	}
	_, persons, _, _ := BuildSummary(items)

	results := make([]BillResult, 0, len(persons))
	for _, p := range persons {
		billID, err := s.DB.CreateBill(t.ID, p.UserID, p.Total)
		if err != nil {
			return nil, fmt.Errorf("生成账单失败: %w", err)
		}
		bill, err := s.DB.GetBillByID(billID)
		if err != nil {
			return nil, err
		}
		if bill.Status == model.BillPaid || bill.Status == model.BillWaived {
			continue // already settled, don't double-charge
		}

		wallet, err := s.DB.GetOrCreateWallet(t.LeaderUserID, p.UserID)
		if err != nil {
			return nil, fmt.Errorf("获取钱包失败: %w", err)
		}
		newBalance, txID, err := s.DB.ApplyWalletChange(wallet.ID, model.TxConsume,
			p.Total.Neg(), model.RefTableBill, &bill.ID, t.LeaderUserID,
			fmt.Sprintf("餐桌 %s 消费", t.Name))
		if err != nil {
			logx.Error("扣款失败",
				"table_id", t.ID, "user_id", p.UserID, "user", p.DisplayName,
				"amount", p.Total.StringFixed(2), "err", err.Error())
			return nil, fmt.Errorf("扣款失败: %w", err)
		}
		if err := s.DB.MarkBillPaid(bill.ID, txID); err != nil {
			return nil, err
		}

		// 资金变动逐笔留痕，供对账追溯
		logx.Info("账单扣款",
			"table_id", t.ID, "table", t.Name, "bill_id", bill.ID, "tx_id", txID,
			"user_id", p.UserID, "user", p.DisplayName,
			"amount", p.Total.StringFixed(2), "balance", newBalance.StringFixed(2),
			"overdrawn", newBalance.IsNegative())

		results = append(results, BillResult{
			UserID:      p.UserID,
			DisplayName: p.DisplayName,
			Amount:      p.Total,
			NewBalance:  newBalance,
			Overdrawn:   newBalance.IsNegative(),
		})
	}

	if err := s.DB.SetTableStatus(t.ID, model.TableSettled, "settled_at"); err != nil {
		return nil, err
	}
	logx.Info("餐桌结算完成", "table_id", t.ID, "table", t.Name, "bills", len(results))
	return results, nil
}

// RefundResult is a per-member reversal outcome.
type RefundResult struct {
	UserID      int64
	DisplayName string
	Amount      decimal.Decimal
	NewBalance  decimal.Decimal
}

// RefundTable reverses every paid bill on a settled round: each member gets
// their money back, bills are marked waived, and the table moves to
// cancelled so it stops looking like a normal completed round. Meant for
// correcting a wrongful settlement (e.g. /paid having charged the wrong
// table) — not a general-purpose "undo an order" for members who changed
// their mind after paying.
func (s *Service) RefundTable(tableID int64, operatorUserID int64) ([]RefundResult, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}
	if t.Status != model.TableSettled {
		return nil, fmt.Errorf("只有已结算（settled）的餐桌可以退款，当前状态：%s", StatusLabel(t.Status))
	}

	bills, err := s.DB.ListBillsByTable(tableID)
	if err != nil {
		return nil, err
	}

	results := make([]RefundResult, 0, len(bills))
	for _, bill := range bills {
		if bill.Status != model.BillPaid {
			continue // 未扣款的账单无需退
		}

		wallet, err := s.DB.GetOrCreateWallet(t.LeaderUserID, bill.UserID)
		if err != nil {
			return nil, fmt.Errorf("获取钱包失败: %w", err)
		}
		newBalance, txID, err := s.DB.ApplyWalletChange(wallet.ID, model.TxRefund,
			bill.Amount, model.RefManual, &t.ID, operatorUserID,
			fmt.Sprintf("餐桌 %s 退款（误结算订正）", t.Name))
		if err != nil {
			logx.Error("退款失败",
				"table_id", t.ID, "bill_id", bill.ID, "user_id", bill.UserID,
				"amount", bill.Amount.StringFixed(2), "err", err.Error())
			return nil, fmt.Errorf("退款失败: %w", err)
		}
		if ok, err := s.DB.MarkBillWaived(bill.ID); err != nil {
			return nil, err
		} else if !ok {
			return nil, fmt.Errorf("账单 #%d 标记退款状态失败（可能已被处理）", bill.ID)
		}

		logx.Info("账单退款",
			"table_id", t.ID, "table", t.Name, "bill_id", bill.ID, "tx_id", txID,
			"user_id", bill.UserID, "user", bill.DisplayName,
			"amount", bill.Amount.StringFixed(2), "balance", newBalance.StringFixed(2))

		results = append(results, RefundResult{
			UserID:      bill.UserID,
			DisplayName: bill.DisplayName,
			Amount:      bill.Amount,
			NewBalance:  newBalance,
		})
	}

	if len(results) == 0 {
		return nil, fmt.Errorf("该餐桌没有已扣款的账单可退")
	}

	ok, err := s.DB.MarkTableRefunded(tableID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("餐桌状态更新失败（可能已被并发处理）")
	}

	logx.Info("餐桌退款完成", "table_id", t.ID, "table", t.Name, "refunds", len(results))
	return results, nil
}

// CancelResult reports what happened when a table was cancelled — whether
// money had to be refunded first.
type CancelResult struct {
	Table    *model.DiningTable
	Refunded bool
	Refunds  []RefundResult // populated only when Refunded is true
}

// CancelTable ends a round regardless of how far it got, covering the gap
// left by /canceltable (open only) and /refund (settled only). Typical
// trigger: the shop never delivers, discovered after the round already
// succeeded or was even paid for.
//
//   - open/succeeded/order_sent/supplement/serving: money hasn't moved. The
//     post-order states may carry unpaid 应收账单 from the moment the order was
//     sent to the shop, but those are dropped rather than refunded, so this is
//     a plain status flip.
//   - settled: money has already left members' wallets, so this reverses
//     every paid bill before marking the table cancelled. Same effect as
//     calling /refund, just reached through one command instead of two.
//   - organizer_paid: not expected to persist (PayAndSettle always carries
//     it through to settled in the same call), but handled defensively by
//     rejecting — an operator hitting this window should retry.
//   - cancelled: already done; rejected so a double-click doesn't look like
//     an error but also doesn't quietly no-op something already handled.
func (s *Service) CancelTable(tableID int64, operatorUserID int64) (*CancelResult, error) {
	t, err := s.DB.GetDiningTable(tableID)
	if err != nil {
		return nil, fmt.Errorf("餐桌不存在")
	}

	switch t.Status {
	case model.TableOpen, model.TableSucceeded, model.TableOrderSent,
		model.TableSupplement, model.TableServing:
		ok, err := s.DB.CancelUnpaidTable(tableID)
		if err != nil {
			return nil, err
		}
		if !ok {
			if fresh, ferr := s.DB.GetDiningTable(tableID); ferr == nil {
				return nil, fmt.Errorf("取消失败，餐桌当前状态：%s", StatusLabel(fresh.Status))
			}
			return nil, fmt.Errorf("取消失败")
		}
		// 桌子终结前清掉未扣款的应收账单（order_sent 生成过），免得留下对不上
		// 实际订单的幽灵应收；已扣款账单不受影响。
		if err := s.DB.DeleteUnpaidBillsByTable(tableID); err != nil {
			logx.Error("清空应收账单失败", "table_id", tableID, "err", err.Error())
		}
		fresh, err := s.DB.GetDiningTable(tableID)
		if err != nil {
			return nil, err
		}
		logx.Info("取消餐桌", "table_id", tableID, "table", t.Name, "previous_status", t.Status)
		return &CancelResult{Table: fresh}, nil

	case model.TableSettled:
		refunds, err := s.RefundTable(tableID, operatorUserID)
		if err != nil {
			return nil, err
		}
		fresh, err := s.DB.GetDiningTable(tableID)
		if err != nil {
			return nil, err
		}
		return &CancelResult{Table: fresh, Refunded: true, Refunds: refunds}, nil

	default:
		return nil, fmt.Errorf("当前状态为 %s，无法取消", StatusLabel(t.Status))
	}
}

// UnclaimResult describes what changed when a restaurant was released.
type UnclaimResult struct {
	Restaurant    *model.Restaurant
	PreviousOwner *model.User
	RoleRevoked   bool // the ex-owner no longer owns any restaurant
	ActiveTables  int  // rounds still referencing this restaurant
}

// UnclaimRestaurant releases a restaurant back to the unclaimed pool. The menu
// and past orders are preserved so a new owner inherits them; only the owner
// binding (and their now-unused shop_owner role) is cleared.
func (s *Service) UnclaimRestaurant(restaurantID int64) (*UnclaimResult, error) {
	rst, err := s.DB.GetRestaurant(restaurantID)
	if err != nil {
		return nil, fmt.Errorf("餐馆不存在")
	}
	if rst.OwnerUserID == 0 {
		return nil, fmt.Errorf("「%s」当前未被认领", rst.Name)
	}

	res := &UnclaimResult{Restaurant: rst}
	if owner, err := s.DB.GetUser(rst.OwnerUserID); err == nil {
		res.PreviousOwner = owner
	}
	// warn the caller if rounds are mid-flight: the ex-owner stops receiving
	// order notifications, though existing tables still settle normally
	if n, err := s.DB.CountActiveTablesByRestaurant(restaurantID); err == nil {
		res.ActiveTables = n
	}

	ownerID := rst.OwnerUserID
	if err := s.DB.UnclaimRestaurant(restaurantID); err != nil {
		return nil, err
	}

	// drop the shop_owner role only if they own nothing else
	if remaining, err := s.DB.CountRestaurantsOwnedBy(ownerID); err == nil && remaining == 0 {
		if err := s.DB.RevokeRole(ownerID, model.RoleShopOwner); err == nil {
			res.RoleRevoked = true
		}
	}

	logx.Info("取消餐馆认领",
		"restaurant_id", restaurantID, "restaurant", rst.Name,
		"previous_owner_id", ownerID, "role_revoked", res.RoleRevoked,
		"active_tables", res.ActiveTables)
	return res, nil
}

// SubmitTopupWeb records a top-up request submitted from the website, whose
// proof is an uploaded image path. It creates the member's wallet under the
// leader on first use, matching the bot's /topup behaviour.
func (s *Service) SubmitTopupWeb(leaderUserID, memberUserID int64, method model.PayMethod,
	amount decimal.Decimal, proofPath, note string) (*model.Wallet, int64, error) {
	if !model.IsActivePayMethod(method) {
		return nil, 0, fmt.Errorf("付款方式仅支持：gcash / cash")
	}
	if !amount.IsPositive() {
		return nil, 0, fmt.Errorf("金额必须为正数")
	}
	wallet, err := s.DB.GetOrCreateWallet(leaderUserID, memberUserID)
	if err != nil {
		return nil, 0, fmt.Errorf("获取钱包失败: %w", err)
	}
	id, err := s.DB.CreateTopupRequestWeb(wallet.ID, method, amount, proofPath, note, memberUserID)
	if err != nil {
		return nil, 0, fmt.Errorf("提交失败: %w", err)
	}
	logx.Info("网站提交充值", "topup_id", id, "wallet_id", wallet.ID,
		"leader_id", leaderUserID, "member_id", memberUserID,
		"method", string(method), "amount", amount.StringFixed(2), "has_proof", proofPath != "")
	return wallet, id, nil
}

// ConfirmTopup approves a pending top-up and credits the member's wallet.
func (s *Service) ConfirmTopup(topupID, leaderUserID int64) (*model.TopupRequest, decimal.Decimal, error) {
	topup, err := s.DB.GetTopupRequest(topupID)
	if err == sql.ErrNoRows {
		return nil, decimal.Zero, fmt.Errorf("充值记录不存在")
	}
	if err != nil {
		return nil, decimal.Zero, err
	}
	if topup.Status != model.TopupPending {
		return nil, decimal.Zero, fmt.Errorf("该充值已处理过（当前状态：%s）", topup.Status)
	}

	wallet, err := s.DB.GetWalletByID(topup.WalletID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	if wallet.LeaderUserID != leaderUserID {
		return nil, decimal.Zero, fmt.Errorf("无权处理该充值")
	}

	if err := s.DB.ConfirmTopupRequest(topup.ID, leaderUserID); err != nil {
		return nil, decimal.Zero, err
	}
	newBalance, txID, err := s.DB.ApplyWalletChange(wallet.ID, model.TxTopup, topup.Amount,
		model.RefTopupRequest, &topup.ID, leaderUserID,
		fmt.Sprintf("%s 充值", PayMethodLabel(topup.Method)))
	if err != nil {
		logx.Error("充值入账失败",
			"topup_id", topup.ID, "wallet_id", wallet.ID,
			"amount", topup.Amount.StringFixed(2), "err", err.Error())
		return nil, decimal.Zero, err
	}
	logx.Info("充值入账",
		"topup_id", topup.ID, "tx_id", txID, "wallet_id", wallet.ID,
		"member_id", wallet.MemberUserID, "leader_id", leaderUserID,
		"method", string(topup.Method), "amount", topup.Amount.StringFixed(2),
		"balance", newBalance.StringFixed(2))
	return topup, newBalance, nil
}
