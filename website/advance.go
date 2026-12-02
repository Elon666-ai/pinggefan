package website

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

type advanceDayMetaView struct {
	ServeDate  string `json:"serve_date"`
	Weekday    int    `json:"weekday"`
	Label      string `json:"label"`
	Selectable bool   `json:"selectable"`
	Reason     string `json:"reason,omitempty"`
}

type advanceItemView struct {
	MenuItemID int64  `json:"menu_item_id"`
	Name       string `json:"name"`
	Unit       string `json:"unit"`
	Quantity   int64  `json:"quantity"`
	UnitPrice  string `json:"unit_price"`
	LineTotal  string `json:"line_total"`
}

type advanceDayView struct {
	ID             int64             `json:"id"`
	ServeDate      string            `json:"serve_date"`
	WeekdayLabel   string            `json:"weekday_label"`
	Status         string            `json:"status"`
	StatusLabel    string            `json:"status_label"`
	AppliedTableID int64             `json:"applied_table_id,omitempty"`
	FailReason     string            `json:"fail_reason,omitempty"`
	TotalQty       int64             `json:"total_qty"`
	TotalAmount    string            `json:"total_amount"`
	Items          []advanceItemView `json:"items"`
}

type advancePlanView struct {
	ID             int64            `json:"id"`
	RestaurantID   int64            `json:"restaurant_id"`
	RestaurantName string           `json:"restaurant_name"`
	Status         string           `json:"status"`
	TotalAmount    string           `json:"total_amount"`
	Days           []advanceDayView `json:"days"`
}

type advanceAuthView struct {
	ID           int64  `json:"id"`
	RestaurantID int64  `json:"restaurant_id"`
	LeaderUserID int64  `json:"leader_user_id"`
	Status       string `json:"status"`
	AuthorizedAt string `json:"authorized_at"`
}

type advanceResponse struct {
	ChatID        int64                `json:"chat_id"`
	WeekStart     string               `json:"week_start"`
	WeekEnd       string               `json:"week_end"`
	WeekLabel     string               `json:"week_label"`
	CurrentWeek   string               `json:"current_week"`
	NextWeek      string               `json:"next_week"`
	AllowNext     bool                 `json:"allow_next"`
	Editable      bool                 `json:"editable"`
	Balance       string               `json:"balance"`
	Days          []advanceDayMetaView `json:"days"`
	Restaurants   []map[string]any     `json:"restaurants"`
	Plans         []advancePlanView    `json:"plans"`
	Menu          []menuItemView       `json:"menu,omitempty"`
	Authorization *advanceAuthView     `json:"authorization,omitempty"`
}

func advanceDayStatusLabel(s model.AdvanceDayStatus) string {
	switch s {
	case model.AdvanceDayPending:
		return "待开桌"
	case model.AdvanceDayApplied:
		return "已自动下单"
	case model.AdvanceDaySkipped:
		return "未点餐"
	case model.AdvanceDayFailed:
		return "需处理"
	case model.AdvanceDayCancelled:
		return "已取消"
	case model.AdvanceDayExpired:
		return "已过期"
	default:
		return string(s)
	}
}

// handleAdvanceGet returns the week, the member's plans, and (when a
// restaurant is selected) its menu + authorization.
func (s *Server) handleAdvanceGet(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	chatID := parseQueryInt(r, "chat_id")
	if chatID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少团 ID"})
		return
	}
	chat, ok := s.requireChatMember(w, r, chatID, u.ID)
	if !ok {
		return
	}

	now := time.Now()
	weekStart, err := s.parseAdvanceWeek(r.URL.Query().Get("week_start"), now)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	restaurantID := parseQueryInt(r, "restaurant_id")

	currentWeek, nextWeek, allowNext := domain.AdvanceAvailableWeeks(now)
	out := advanceResponse{
		ChatID:      chatID,
		WeekStart:   weekStart.Format("2006-01-02"),
		WeekEnd:     weekStart.AddDate(0, 0, 4).Format("2006-01-02"),
		CurrentWeek: currentWeek.Format("2006-01-02"),
		NextWeek:    nextWeek.Format("2006-01-02"),
		AllowNext:   allowNext,
		Editable:    domain.AllowAdvanceWeekStart(weekStart, now),
		Days:        advanceWeekDays(weekStart, now),
		Restaurants: []map[string]any{},
		Plans:       []advancePlanView{},
	}
	out.WeekLabel = advanceWeekLabel(weekStart, now)

	if list, err := s.db.ListClaimedRestaurants(); err == nil {
		for _, rst := range list {
			out.Restaurants = append(out.Restaurants, map[string]any{"id": rst.ID, "name": rst.Name})
		}
	}

	if wallet, err := s.db.GetWallet(chat.LeaderUserID, u.ID); err == nil {
		out.Balance = wallet.Balance.StringFixed(2)
	} else if err == sql.ErrNoRows {
		out.Balance = "0.00"
	}

	if plans, err := s.db.ListAdvancePlans(u.ID, chatID, weekStart); err == nil {
		for i := range plans {
			out.Plans = append(out.Plans, s.toAdvancePlanView(&plans[i]))
		}
	}

	if restaurantID != 0 {
		if items, err := s.db.ListMenuItems(restaurantID); err == nil {
			for _, it := range items {
				out.Menu = append(out.Menu, menuItemView{
					ID: it.ID, Seq: it.Seq, Name: it.Name,
					Price: it.Price.StringFixed(2), Unit: it.Unit,
				})
			}
		}
		if auth, err := s.db.GetAdvanceAuthorization(u.ID, chatID, restaurantID); err == nil {
			out.Authorization = &advanceAuthView{
				ID: auth.ID, RestaurantID: auth.RestaurantID,
				LeaderUserID: auth.LeaderUserID, Status: auth.Status,
				AuthorizedAt: auth.AuthorizedAt.Format(time.RFC3339),
			}
		}
	}

	writeJSON(w, http.StatusOK, out)
}

func advanceWeekDays(weekStart, now time.Time) []advanceDayMetaView {
	editable := domain.AllowAdvanceWeekStart(weekStart, now)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	out := make([]advanceDayMetaView, 0, 5)
	for i := 0; i < 5; i++ {
		d := weekStart.AddDate(0, 0, i)
		day := advanceDayMetaView{
			ServeDate: d.Format("2006-01-02"),
			Weekday:   int(d.Weekday()),
			Label:     model.WeekdayLabel(int(d.Weekday())),
		}
		switch {
		case !editable:
			day.Reason = "该周不可编辑"
		case !d.After(today):
			day.Reason = "只能提前点明天及以后"
		default:
			day.Selectable = true
		}
		out = append(out, day)
	}
	return out
}

func advanceWeekLabel(weekStart, now time.Time) string {
	current, next, allowNext := domain.AdvanceAvailableWeeks(now)
	switch {
	case weekStart.Equal(current):
		return "本周"
	case allowNext && weekStart.Equal(next):
		return "下周"
	default:
		return "该周"
	}
}

func (s *Server) parseAdvanceWeek(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	current, next, _ := domain.AdvanceAvailableWeeks(now)
	if raw == "" {
		return domain.DefaultAdvanceWeekStart(now), nil
	}
	d, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("周起始日期格式错误")
	}
	d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.Local)
	if !d.Equal(current) && !d.Equal(next) {
		return time.Time{}, fmt.Errorf("只能查看本周或下周")
	}
	return d, nil
}

func (s *Server) toAdvancePlanView(p *model.AdvancePlan) advancePlanView {
	v := advancePlanView{
		ID: p.ID, RestaurantID: p.RestaurantID, Status: p.Status,
		Days: []advanceDayView{},
	}
	if rst, err := s.db.GetRestaurant(p.RestaurantID); err == nil {
		v.RestaurantName = rst.Name
	}
	total := decimal.Zero
	for _, d := range p.Days {
		day := advanceDayView{
			ID: d.ID, ServeDate: d.ServeDate.Format("2006-01-02"),
			WeekdayLabel: model.WeekdayLabel(int(d.ServeDate.Weekday())),
			Status:       string(d.Status), StatusLabel: advanceDayStatusLabel(d.Status),
			FailReason: d.FailReason, TotalQty: d.TotalQty,
			TotalAmount: d.TotalAmount.StringFixed(2),
			Items:       []advanceItemView{},
		}
		if d.AppliedTableID != nil {
			day.AppliedTableID = *d.AppliedTableID
		}
		for _, it := range d.Items {
			day.Items = append(day.Items, advanceItemView{
				MenuItemID: it.MenuItemID, Name: it.MenuItemName, Unit: it.Unit,
				Quantity: it.Quantity, UnitPrice: it.UnitPrice.StringFixed(2),
				LineTotal: it.UnitPrice.Mul(decimal.NewFromInt(it.Quantity)).StringFixed(2),
			})
		}
		total = total.Add(d.TotalAmount)
		v.Days = append(v.Days, day)
	}
	v.TotalAmount = total.StringFixed(2)
	return v
}

// handleAdvanceSave validates and saves a weekly plan. The plan itself is
// website-only; saving it may also place it on an already-open table.
func (s *Server) handleAdvanceSave(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var body struct {
		ChatID       int64  `json:"chat_id"`
		RestaurantID int64  `json:"restaurant_id"`
		WeekStart    string `json:"week_start"`
		Authorize    bool   `json:"authorize"`
		Days         []struct {
			ServeDate string `json:"serve_date"`
			Items     []struct {
				MenuItemID int64 `json:"menu_item_id"`
				Qty        int64 `json:"qty"`
			} `json:"items"`
		} `json:"days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if _, ok := s.requireChatMember(w, r, body.ChatID, u.ID); !ok {
		return
	}
	weekStart, err := s.parseAdvanceWeek(body.WeekStart, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	in := domain.AdvancePlanInput{
		UserID:       u.ID,
		ChatID:       body.ChatID,
		RestaurantID: body.RestaurantID,
		WeekStart:    weekStart,
		Authorize:    body.Authorize,
	}
	for _, d := range body.Days {
		sd, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(d.ServeDate), time.Local)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "用餐日期格式错误"})
			return
		}
		day := domain.AdvanceDayInput{ServeDate: sd}
		for _, it := range d.Items {
			day.Items = append(day.Items, domain.AdvanceItemInput{
				MenuItemID: it.MenuItemID, Quantity: it.Qty,
			})
		}
		in.Days = append(in.Days, day)
	}

	view, err := s.svc.SaveAdvancePlan(in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// If the matching table is already open, place the new plan immediately.
	applied := 0
	if table, err := s.db.GetOpenTableByChat(body.ChatID); err == nil && table != nil &&
		table.RestaurantID == body.RestaurantID {
		if res, err := s.svc.ApplyAdvanceOrders(table); err == nil && res != nil {
			applied = res.Applied
		}
	}
	logx.Info("网站保存提前点餐",
		"plan_id", view.Plan.ID, "user_id", u.ID, "chat_id", body.ChatID,
		"restaurant_id", body.RestaurantID, "week_start", weekStart.Format("2006-01-02"),
		"applied_now", applied)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "plan": s.toAdvancePlanView(view.Plan), "applied_now": applied,
	})
}

func (s *Server) handleAdvanceCancel(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "计划 ID 无效"})
		return
	}
	if err := s.svc.CancelAdvancePlan(id, u.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdvanceRetry(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "提前点餐 ID 无效"})
		return
	}
	if err := s.svc.RetryAdvanceDay(id, u.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdvanceRevoke(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "授权 ID 无效"})
		return
	}
	auth, err := s.db.GetAdvanceAuthorizationByID(id)
	if err != nil || auth.UserID != u.ID {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "授权不存在"})
		return
	}
	if err := s.db.RevokeAdvanceAuthorization(auth.ID, u.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	cancelled, _ := s.db.CancelPendingAdvanceDaysForAuth(auth.UserID, auth.ChatID, auth.RestaurantID)
	logx.Info("撤销提前点餐授权",
		"auth_id", auth.ID, "user_id", u.ID, "cancelled_days", cancelled)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled_days": cancelled})
}

func parseQueryInt(r *http.Request, name string) int64 {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return 0
	}
	var n int64
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	return n
}
