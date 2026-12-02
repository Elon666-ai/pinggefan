package website

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

var errBadDeadline = errors.New("时间格式错误")

func decimalFromInt(n int64) decimal.Decimal { return decimal.NewFromInt(n) }

// tableView is the JSON shape for a group-buy round in lists.
type tableView struct {
	ID                   int64  `json:"id"`
	Name                 string `json:"name"`
	Status               string `json:"status"`
	StatusLabel          string `json:"status_label"`
	RestaurantID         int64  `json:"restaurant_id"`
	RestaurantName       string `json:"restaurant_name"`
	ChatID               int64  `json:"chat_id"`
	LeaderUserID         int64  `json:"leader_user_id"`
	Deadline             string `json:"deadline"`
	ServeDate            string `json:"serve_date"`
	MealType             string `json:"meal_type"`
	MealTypeLabel        string `json:"meal_type_label"`
	MinQuantity          int64  `json:"min_quantity"`
	TotalQuantity        int64  `json:"total_quantity"`
	AcceptingSupplements bool   `json:"accepting_supplements"`
	SupplementDeadline   string `json:"supplement_deadline,omitempty"`
	DeliveryAddress      string `json:"delivery_address"`
	DeliveryTime         string `json:"delivery_time"`
	ContactName          string `json:"contact_name"`
	ContactPhone         string `json:"contact_phone"`
	ContactTime          string `json:"contact_time"`
}

func mealTypeOf(t *model.DiningTable) string {
	if t != nil && t.MealType == model.MealDinner {
		return model.MealDinner
	}
	return model.MealLunch
}

func (s *Server) toTableView(t *model.DiningTable) tableView {
	v := tableView{
		ID:              t.ID,
		Name:            t.Name,
		Status:          string(t.Status),
		StatusLabel:     domain.StatusLabel(t.Status),
		RestaurantID:    t.RestaurantID,
		ChatID:          t.ChatID,
		LeaderUserID:    t.LeaderUserID,
		Deadline:        t.Deadline.Format(time.RFC3339),
		ServeDate:       domain.TableServeDate(t).Format("2006-01-02"),
		MealType:        mealTypeOf(t),
		MealTypeLabel:   model.MealTypeLabel(mealTypeOf(t)),
		MinQuantity:     t.MinQuantity,
		TotalQuantity:   t.TotalQuantity,
		RestaurantName:  "",
		DeliveryAddress: t.DeliveryAddress,
		DeliveryTime:    t.DeliveryTime,
		ContactName:     t.ContactName,
		ContactPhone:    t.ContactPhone,
		ContactTime:     t.ContactTime,
	}
	if rst, err := s.db.GetRestaurant(t.RestaurantID); err == nil {
		v.RestaurantName = rst.Name
	}
	if t.AcceptingSupplements(time.Now()) {
		v.AcceptingSupplements = true
		v.SupplementDeadline = t.SupplementDeadline.Format(time.RFC3339)
	}
	return v
}

// handleOpenTable lets a group leader open a new round from the website. It
// reuses Service.OpenTable, the same entry point the bot wizard uses.
func (s *Server) handleOpenTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var body struct {
		ChatID           int64  `json:"chat_id"`
		RestaurantID     int64  `json:"restaurant_id"`
		Name             string `json:"name"`
		MinQuantity      int64  `json:"min_quantity"`
		Deadline         string `json:"deadline"`
		ServeDate        string `json:"serve_date"`
		MealType         string `json:"meal_type"`
		SupplementCutoff string `json:"supplement_cutoff"`
		DeliveryAddress  string `json:"delivery_address"`
		DeliveryTime     string `json:"delivery_time"`
		ContactName      string `json:"contact_name"`
		ContactPhone     string `json:"contact_phone"`
		ContactTime      string `json:"contact_time"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if _, ok := s.requireGroupLeader(w, r, body.ChatID, u.ID); !ok {
		return
	}
	deadline, err := parseWebDeadline(body.Deadline)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "截止时间格式错误"})
		return
	}
	serveDate, err := parseWebDate(body.ServeDate, deadline)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "用餐日期格式错误"})
		return
	}
	cutoff, err := parseCutoffMinutes(body.SupplementCutoff)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	t, err := s.svc.OpenTable(domain.OpenTableInput{
		ChatID:                  body.ChatID,
		LeaderUserID:            u.ID,
		RestaurantID:            body.RestaurantID,
		Name:                    body.Name,
		MinQuantity:             body.MinQuantity,
		Deadline:                deadline,
		ServeDate:               serveDate,
		MealType:                body.MealType,
		SupplementCutoffMinutes: cutoff,
		DeliveryAddress:         strings.TrimSpace(body.DeliveryAddress),
		DeliveryTime:            strings.TrimSpace(body.DeliveryTime),
		ContactName:             strings.TrimSpace(body.ContactName),
		ContactPhone:            strings.TrimSpace(body.ContactPhone),
		ContactTime:             strings.TrimSpace(body.ContactTime),
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.announceTableOpen(t)
	writeJSON(w, http.StatusOK, map[string]any{"table": s.toTableView(t)})
}

// announceTableOpen posts and pins the group announcement for a newly opened
// table, mirroring the bot's /opentable. Best-effort: skipped when the group
// has no Telegram binding or the bot isn't wired in.
func (s *Server) announceTableOpen(t *model.DiningTable) {
	chat, err := s.db.GetChatByID(t.ChatID)
	if err != nil || chat.TelegramChatID == 0 || s.notifier == nil {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🍚 开桌成功！#%d\n\n", t.ID)
	fmt.Fprintf(&sb, "餐桌：%s\n", t.Name)
	if rst, err := s.db.GetRestaurant(t.RestaurantID); err == nil {
		fmt.Fprintf(&sb, "餐馆：%s\n", rst.Name)
	}
	fmt.Fprintf(&sb, "用餐：%s\n门槛：%d 份\n截止：%s\n",
		domain.TableServeDate(t).Format("01-02"), t.MinQuantity, t.Deadline.Format("01-02 15:04"))
	if t.SupplementDeadline != nil {
		fmt.Fprintf(&sb, "补餐截止：%s\n", t.SupplementDeadline.Format("01-02 15:04"))
	}
	sb.WriteString("在群里发「编号 份数」点餐，或到网站点餐。")
	if msgID := s.notifier.NotifyChatPinned(chat.TelegramChatID, sb.String()); msgID != 0 {
		if err := s.db.SetTablePinnedMessage(t.ID, int(msgID)); err != nil {
			logx.Warn("记录置顶消息 id 失败", "table_id", t.ID, "err", err.Error())
		}
	}
}

// tableDetail is the full view of one round: menu, the caller's order, the
// aggregated summary and what the caller is allowed to do.
type tableDetail struct {
	Table      tableView           `json:"table"`
	Restaurant map[string]any      `json:"restaurant"`
	Menu       []menuItemView      `json:"menu"`
	MyItems    []myItemView        `json:"my_items"`
	Summary    tableSummaryView    `json:"summary"`
	Can        tablePermsView      `json:"can"`
	Membership tableMembershipView `json:"membership"`
	DailyMenu  *dailyMenuView      `json:"daily_menu,omitempty"`
}

type dailyMenuView struct {
	Meal      string                `json:"meal"`
	MealLabel string                `json:"meal_label"`
	Weekday   int                   `json:"weekday"`
	Options   []dailyMenuOptionView `json:"options"`
}

type dailyMenuOptionView struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
}

// tableMembershipView tells the SPA whether the caller may order here, and if
// not, whether a join request is already pending.
type tableMembershipView struct {
	IsMember   bool   `json:"is_member"`
	IsLeader   bool   `json:"is_leader"`
	JoinStatus string `json:"join_status"` // none / pending / approved / rejected
}

// tableMembership resolves the caller's relationship to a table's group.
func (s *Server) tableMembership(t *model.DiningTable, userID int64) (isLeader, isMember bool, joinStatus string) {
	if chat, err := s.db.GetChatByID(t.ChatID); err == nil {
		isLeader = chat.LeaderUserID == userID
	}
	isMember = isLeader
	if !isMember {
		if ok, _ := s.db.IsChatMember(t.ChatID, userID); ok {
			isMember = true
		}
	}
	if !isMember {
		if jr, err := s.db.GetJoinRequest(t.ChatID, userID); err == nil {
			joinStatus = jr.Status
		}
	}
	if joinStatus == "" {
		joinStatus = "none"
	}
	return
}

type menuItemView struct {
	ID    int64  `json:"id"`
	Seq   int64  `json:"seq"`
	Name  string `json:"name"`
	Price string `json:"price"`
	Unit  string `json:"unit"`
}

type myItemView struct {
	MenuItemID int64  `json:"menu_item_id"`
	Name       string `json:"name"`
	Quantity   int64  `json:"quantity"`
	LineTotal  string `json:"line_total"`
	Note       string `json:"note,omitempty"`
}

type tableSummaryView struct {
	Quantity   int64           `json:"quantity"`
	GrandTotal string          `json:"grand_total"`
	FreeRice   int             `json:"free_rice"`
	Persons    []personView    `json:"persons"`
	Dishes     []dishTotalView `json:"dishes"`
}

type personView struct {
	UserID      int64  `json:"user_id"`
	DisplayName string `json:"display_name"`
	Total       string `json:"total"`
}

type dishTotalView struct {
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Quantity int64  `json:"quantity"`
	Amount   string `json:"amount"`
}

type tablePermsView struct {
	Order      bool `json:"order"`
	Supplement bool `json:"supplement"`
	Reorder    bool `json:"reorder"`
	Cancel     bool `json:"cancel"`
	Manage     bool `json:"manage"`
}

func (s *Server) handleTableDetail(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	// 任何人登录后都可查看正在拼团的餐桌（用于发现与申请加入）；
	// 只有成员才能点餐，见 Can.* 与下方的下单接口校验。
	isLeader, isMember, joinStatus := s.tableMembership(t, u.ID)
	detail, err := s.buildTableDetail(t, u.ID, isLeader, isMember, joinStatus)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleJoinTable lets any logged-in user request to join the group behind a
// table. No invite code is needed: the leader approves, then they become a
// member (chat_members) and can order on the group's tables.
func (s *Server) handleJoinTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	if _, isMember, _ := s.tableMembership(t, u.ID); isMember {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "你已在本团，可直接点餐"})
		return
	}
	chat, err := s.db.GetChatByID(t.ChatID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "团不存在"})
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	_ = decodeJSON(r, &body)
	if err := s.db.UpsertJoinRequest(t.ChatID, u.ID, strings.TrimSpace(body.Message)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "申请失败"})
		return
	}
	s.notifyJoinRequest(chat, u)
	logx.Info("加入申请", "chat_id", t.ChatID, "user_id", u.ID, "table_id", t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "pending"})
}

// notifyJoinRequest pings the group leader so the request isn't missed.
func (s *Server) notifyJoinRequest(chat *model.Chat, applicant *model.User) {
	leader, err := s.db.GetUser(chat.LeaderUserID)
	if err != nil || leader.TelegramChatID == 0 {
		return
	}
	_, _ = s.db.Enqueue(&model.Notification{
		Channel: model.NotifyTelegramUser, TargetID: leader.TelegramChatID,
		Kind: "join_request", RefType: "chat", RefID: chat.ID,
		Payload: fmt.Sprintf("🔔 %s 申请加入「%s」，请到网站团主后台同意。", applicant.DisplayName, chat.Title),
	})
}

func (s *Server) buildTableDetail(t *model.DiningTable, userID int64, isLeader, isMember bool, joinStatus string) (*tableDetail, error) {
	d := &tableDetail{Table: s.toTableView(t)}
	d.Membership = tableMembershipView{IsMember: isMember, IsLeader: isLeader, JoinStatus: joinStatus}

	d.Restaurant = map[string]any{"id": t.RestaurantID}
	if rst, err := s.db.GetRestaurant(t.RestaurantID); err == nil {
		d.Restaurant["name"] = rst.Name
		d.Restaurant["order_contact"] = rst.OrderContact
	}

	d.Menu = []menuItemView{}
	if items, err := s.db.ListMenuItems(t.RestaurantID); err == nil {
		for _, it := range items {
			d.Menu = append(d.Menu, menuItemView{
				ID: it.ID, Seq: it.Seq, Name: it.Name,
				Price: it.Price.StringFixed(2), Unit: it.Unit,
			})
		}
	}

	// 非成员看不到"我的点单"，也无法点餐，只能查看进度并申请加入
	d.MyItems = []myItemView{}
	if isMember {
		if items, err := s.db.ListUserTableItems(t.ID, userID); err == nil {
			for _, it := range items {
				d.MyItems = append(d.MyItems, myItemView{
					MenuItemID: it.MenuItemID, Name: it.MenuItemName, Quantity: it.Quantity,
					LineTotal: it.Price.Mul(decimalFromInt(it.Quantity)).StringFixed(2),
					Note:      it.Note,
				})
			}
		}
	}

	d.Summary = tableSummaryView{Persons: []personView{}, Dishes: []dishTotalView{}}
	if items, err := s.db.ListTableItems(t.ID); err == nil {
		dishes, persons, total, qty := domain.BuildSummary(items)
		d.Summary.Quantity = qty
		d.Summary.GrandTotal = total.StringFixed(2)
		if rst, rerr := s.db.GetRestaurant(t.RestaurantID); rerr == nil {
			d.Summary.FreeRice = domain.FreeRiceCount(rst, dishes)
		}
		for _, p := range persons {
			d.Summary.Persons = append(d.Summary.Persons, personView{
				UserID: p.UserID, DisplayName: p.DisplayName, Total: p.Total.StringFixed(2),
			})
		}
		for _, dd := range dishes {
			d.Summary.Dishes = append(d.Summary.Dishes, dishTotalView{
				Name: dd.Name, Unit: dd.Unit, Quantity: dd.Quantity,
				Amount: dd.Price.Mul(decimalFromInt(dd.Quantity)).StringFixed(2),
			})
		}
	}

	if has, err := s.db.HasDailyMenuOptions(t.RestaurantID); err == nil && has {
		weekday := int(domain.TableServeDate(t).Weekday())
		if weekday == 0 {
			weekday = 7
		}
		meal := mealTypeOf(t)
		if opts, oerr := s.db.ListDailyMenuOptions(t.RestaurantID, weekday, meal); oerr == nil && len(opts) > 0 {
			dv := &dailyMenuView{
				Meal: meal, MealLabel: model.MealTypeLabel(meal),
				Weekday: weekday, Options: []dailyMenuOptionView{},
			}
			for _, o := range opts {
				kindLabel := "素"
				if o.Kind == "meat" {
					kindLabel = "荤"
				}
				dv.Options = append(dv.Options, dailyMenuOptionView{
					Code: o.Code, Name: o.Name, Kind: o.Kind, KindLabel: kindLabel,
				})
			}
			d.DailyMenu = dv
		}
	}

	supplementing := t.AcceptingSupplements(time.Now())
	d.Can = tablePermsView{
		// 点餐本身即入团：非成员也可以直接点餐，成功后写入 chat_members。
		Order:      t.Status == model.TableOpen,
		Supplement: isMember && supplementing,
		Reorder:    isMember && (t.Status == model.TableOrderSent || t.Status == model.TableSupplement),
		Cancel:     isMember && (t.Status == model.TableOpen || supplementing),
		Manage:     isLeader,
	}
	return d, nil
}

// handlePlaceOrder covers both normal ordering (open table) and supplemental
// ordering (post-order window); the table's status decides which.
func (s *Server) handlePlaceOrder(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	var body struct {
		MenuItemID int64  `json:"menu_item_id"`
		Qty        int64  `json:"qty"`
		Note       string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	// 点餐即入团：不再要求先成为成员或等待团主审批。

	switch {
	case t.Status == model.TableOpen:
		res, err := s.svc.PlaceOrderWithNote(tableID, u.ID, body.MenuItemID, body.Qty, body.Note)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		progress := fmt.Sprintf("本桌共 %d 份", res.TotalQty)
		if res.Remaining > 0 {
			progress += fmt.Sprintf("，还差 %d 份成团", res.Remaining)
		} else {
			progress += "，已达标"
		}
		s.notifyMember(u.ID, fmt.Sprintf(
			"✅ 已下单（网站）\n餐桌：#%d %s\n%s ×%d = %s\n%s",
			t.ID, t.Name, res.Item.Name, body.Qty,
			res.Item.Price.Mul(decimalFromInt(body.Qty)).StringFixed(2), progress))
		s.respondWithDetail(w, tableID, u.ID, map[string]any{
			"mode": "order", "new_qty": res.NewQty, "total_qty": res.TotalQty,
			"remaining": res.Remaining,
		})
	case t.AcceptingSupplements(time.Now()):
		res, err := s.svc.PlaceSupplementOrder(tableID, u.ID, body.MenuItemID, body.Qty)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		deadline := ""
		if res.Table.SupplementDeadline != nil {
			deadline = "\n补餐截止 " + res.Table.SupplementDeadline.Format("01-02 15:04")
		}
		s.notifyMember(u.ID, fmt.Sprintf(
			"🍚 补餐已提交（网站）\n餐桌：#%d %s\n%s ×%d = %s%s",
			t.ID, t.Name, res.ItemName, res.Quantity, res.LineTotal.StringFixed(2), deadline))
		s.enqueueSupplementOrder(t, res.OwnerText)
		s.respondWithDetail(w, tableID, u.ID, map[string]any{
			"mode": "supplement", "item": res.ItemName, "qty": res.Quantity,
		})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "当前不在点餐时间"})
	}
}

// enqueueSupplementOrder delivers a supplemental line to the shop owner via the
// durable outbox (best-effort; the order is already recorded either way).
func (s *Server) enqueueSupplementOrder(t *model.DiningTable, orderText string) {
	rst, err := s.db.GetRestaurant(t.RestaurantID)
	if err != nil {
		return
	}
	owner, err := s.db.GetUser(rst.OwnerUserID)
	if err != nil || owner.TelegramChatID == 0 {
		return
	}
	if _, err := s.db.Enqueue(&model.Notification{
		Channel:  model.NotifyTelegramUser,
		TargetID: owner.TelegramChatID,
		Kind:     "supplement_owner",
		RefType:  "table",
		RefID:    t.ID,
		Payload:  orderText,
	}); err != nil {
		logx.Warn("补餐订单入队失败", "table_id", t.ID, "err", err.Error())
	}
}

func (s *Server) respondWithDetail(w http.ResponseWriter, tableID, userID int64, extra map[string]any) {
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": extra})
		return
	}
	isLeader, isMember, joinStatus := s.tableMembership(t, userID)
	detail, err := s.buildTableDetail(t, userID, isLeader, isMember, joinStatus)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": extra})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": extra, "detail": detail})
}

// handleCancelItem removes one dish from the caller's order.
func (s *Server) handleCancelItem(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	itemID, ok := parseID(r, "itemId")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "菜品 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	if _, ok := s.requireChatMember(w, r, t.ChatID, u.ID); !ok {
		return
	}
	if err := s.svc.CancelOrderItem(tableID, u.ID, itemID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.respondWithDetail(w, tableID, u.ID, map[string]any{"mode": "cancel"})
}

// handleReorder replaces the caller's whole order on a table with one dish.
func (s *Server) handleReorder(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	var body struct {
		MenuItemID int64 `json:"menu_item_id"`
		Qty        int64 `json:"qty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	if _, ok := s.requireChatMember(w, r, t.ChatID, u.ID); !ok {
		return
	}
	res, err := s.svc.ReorderTable(tableID, u.ID, body.MenuItemID, body.Qty)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.respondWithDetail(w, tableID, u.ID, map[string]any{
		"mode": "reorder", "item": res.ItemName, "qty": res.Quantity,
		"line_total": res.LineTotal.StringFixed(2),
	})
}

// handleCancelTable lets the group leader cancel a round from the website.
func (s *Server) handleCancelTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	if _, ok := s.requireGroupLeader(w, r, t.ChatID, u.ID); !ok {
		return
	}
	res, err := s.svc.CancelTable(tableID, u.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.notifyCancelledGroup(res)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "table": s.toTableView(res.Table), "refunded": res.Refunded,
	})
}

// notifyCancelledGroup posts the cancellation (and any refunds it triggered) to
// the bound Telegram group, matching the bot's /canceltable message.
func (s *Server) notifyCancelledGroup(res *domain.CancelResult) {
	t := res.Table
	var sb strings.Builder
	if res.Refunded && len(res.Refunds) > 0 {
		fmt.Fprintf(&sb, "🛑 餐桌「%s」已取消，已退回全部扣款：\n\n", t.Name)
		for _, rf := range res.Refunds {
			fmt.Fprintf(&sb, "%s 退 %s，余额 %s\n", rf.DisplayName,
				rf.Amount.StringFixed(2), rf.NewBalance.StringFixed(2))
		}
	} else {
		fmt.Fprintf(&sb, "🛑 餐桌「%s」已取消。", t.Name)
	}
	s.notifyGroupEvent(t.ChatID, t.ID, "table_cancel", sb.String())
}

// handleCloseTable lets the group leader end collection early and dispatch the
// order to the shop. The order goes through the durable outbox; if the shop
// owner has never linked to the bot, the text is returned for manual sending.
func (s *Server) handleCloseTable(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	tableID, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(tableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	if _, ok := s.requireGroupLeader(w, r, t.ChatID, u.ID); !ok {
		return
	}
	res, err := s.svc.CloseTableManually(t)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	dispatched := false
	if res.OrderText != "" {
		rst, rerr := s.db.GetRestaurant(t.RestaurantID)
		if rerr == nil {
			if owner, oerr := s.db.GetUser(rst.OwnerUserID); oerr == nil && owner.TelegramChatID != 0 {
				if _, eerr := s.db.Enqueue(&model.Notification{
					Channel:  model.NotifyTelegramUser,
					TargetID: owner.TelegramChatID,
					Kind:     "order_owner",
					RefType:  "table",
					RefID:    t.ID,
					Payload:  res.OrderText,
				}); eerr == nil {
					dispatched = true
				}
			}
		}
	}
	logx.Info("网站提前截单", "table_id", t.ID, "leader_id", u.ID, "dispatched", dispatched)

	fresh, _ := s.db.GetDiningTable(t.ID)
	out := map[string]any{
		"ok":         true,
		"dispatched": dispatched,
		"order_text": res.OrderText,
	}
	if fresh != nil {
		out["table"] = s.toTableView(fresh)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleResendOrder regenerates a table's order from its current items and
// delivery info and dispatches it to the shop owner again — used to fix an
// order that was sent before the delivery address was filled in.
func (s *Server) handleResendOrder(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTableForAction(w, r)
	if !ok {
		return
	}
	t2, text, err := s.svc.ResendOrder(t.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dispatched := false
	if rst, rerr := s.db.GetRestaurant(t2.RestaurantID); rerr == nil {
		if owner, oerr := s.db.GetUser(rst.OwnerUserID); oerr == nil && owner.TelegramChatID != 0 {
			if _, eerr := s.db.Enqueue(&model.Notification{
				Channel:  model.NotifyTelegramUser,
				TargetID: owner.TelegramChatID,
				Kind:     "order_owner",
				RefType:  "table",
				RefID:    t2.ID,
				Payload:  text,
			}); eerr == nil {
				dispatched = true
			}
		}
	}
	logx.Info("网站重发订单", "table_id", t2.ID, "dispatched", dispatched)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "dispatched": dispatched, "order_text": text,
	})
}

// parseWebDeadline accepts a datetime-local value ("2006-01-02T15:04") or
// RFC3339, in the server's local zone.
func parseWebDeadline(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errBadDeadline
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, time.Local); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation(time.RFC3339, s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, errBadDeadline
}

// parseWebDate parses a "YYYY-MM-DD" serve date. An empty value falls back to
// the deadline's calendar day, matching Service.OpenTable's default.
func parseWebDate(s string, deadline time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Date(deadline.Year(), deadline.Month(), deadline.Day(), 0, 0, 0, 0, time.Local), nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, errBadDeadline
	}
	return t, nil
}

// parseCutoffMinutes accepts a "HH:MM" supplement cutoff as minutes since
// midnight. Empty means "use the domain default (09:00)".
func parseCutoffMinutes(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("补餐截止时间格式错误")
	}
	return t.Hour()*60 + t.Minute(), nil
}
