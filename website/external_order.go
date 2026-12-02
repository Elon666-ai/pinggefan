package website

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// requireAPIToken authenticates an external API request via
// "Authorization: Bearer <token>" or "X-API-Token: <token>".
func (s *Server) requireAPIToken(w http.ResponseWriter, r *http.Request) (*model.User, bool) {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(token) > 7 && strings.EqualFold(token[:7], "Bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-API-Token"))
	}
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "缺少 API Token"})
		return nil, false
	}
	u, err := s.db.GetUserByAPIToken(token)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "API Token 无效"})
		return nil, false
	}
	_ = s.db.TouchUserAPIToken(u.ID)
	return u, true
}

// handleExternalOrder is the external ordering endpoint. The first successful
// call creates the member's order; later calls return that same order and
// never modify it (no cancel/re-order).
func (s *Server) handleExternalOrder(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAPIToken(w, r)
	if !ok {
		return
	}
	var body struct {
		ChatID  int64 `json:"chat_id"`
		TableID int64 `json:"table_id"`
		Items   []struct {
			MenuItemID int64 `json:"menu_item_id"`
			Seq        int64 `json:"seq"`
			Qty        int64 `json:"qty"`
		} `json:"items"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if body.TableID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 table_id"})
		return
	}
	in := domain.ExternalOrderInput{
		UserID: u.ID, ChatID: body.ChatID, TableID: body.TableID,
	}
	for _, it := range body.Items {
		in.Items = append(in.Items, domain.ExternalOrderItemInput{
			MenuItemID: it.MenuItemID, Seq: it.Seq, Quantity: it.Qty,
		})
	}

	res, err := s.svc.PlaceExternalOrder(in)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, domain.ErrExternalNoTable), errors.Is(err, domain.ErrExternalClosed):
			status = http.StatusConflict
		case errors.Is(err, domain.ErrExternalDebt):
			status = http.StatusPaymentRequired
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	logx.Info("外部 API 点餐",
		"user_id", u.ID, "chat_id", res.Chat.ID, "table_id", res.Table.ID,
		"duplicate", res.Duplicate, "qty", res.TotalQty)
	writeJSON(w, http.StatusOK, s.externalOrderResponse(res))
}

// handleExternalTables lists open tables in the caller's groups. This is how
// an external integration discovers the globally unique table_id without
// scraping the website.
func (s *Server) handleExternalTables(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAPIToken(w, r)
	if !ok {
		return
	}
	chatID := parseQueryInt(r, "chat_id")
	ids, err := s.db.ListOpenTableIDsForUser(u.ID, chatID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	tables := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		t, err := s.db.GetDiningTable(id)
		if err != nil {
			continue
		}
		chat, _ := s.db.GetChatByID(t.ChatID)
		rst, _ := s.db.GetRestaurant(t.RestaurantID)
		order, _ := s.db.GetUserTableOrder(t.ID, u.ID)
		tables = append(tables, externalTableSummary(t, chat, rst, order))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
}

// handleExternalTableDetail returns one table with its menu and the caller's
// current order, so an external client can choose menu_item_id/seq safely.
func (s *Server) handleExternalTableDetail(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAPIToken(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐桌 ID 无效"})
		return
	}
	t, err := s.db.GetDiningTable(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐桌不存在"})
		return
	}
	chat, err := s.db.GetChatByID(t.ChatID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "团不存在"})
		return
	}
	isMember := chat.LeaderUserID == u.ID
	if !isMember {
		isMember, _ = s.db.IsChatMember(chat.ID, u.ID)
	}
	// 非成员也能查看开放点餐的餐桌，以便直接点餐并入团；已结束的餐桌仍只对成员开放。
	if !isMember && t.Status != model.TableOpen {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "你不是该团成员"})
		return
	}
	rst, err := s.db.GetRestaurant(t.RestaurantID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐馆不存在"})
		return
	}
	menu := []menuItemView{}
	if items, err := s.db.ListMenuItems(t.RestaurantID); err == nil {
		for _, it := range items {
			menu = append(menu, menuItemView{
				ID: it.ID, Seq: it.Seq, Name: it.Name,
				Price: it.Price.StringFixed(2), Unit: it.Unit,
			})
		}
	}
	order, _ := s.db.GetUserTableOrder(t.ID, u.ID)
	balanceDec := decimal.Zero
	if wallet, err := s.db.GetWallet(t.LeaderUserID, u.ID); err == nil {
		balanceDec = wallet.Balance
	}
	balance := balanceDec.StringFixed(2)

	canOrder := t.Status == model.TableOpen && order.TotalQty == 0 && !balanceDec.IsNegative()
	message := "可以点餐"
	switch {
	case order.TotalQty > 0:
		message = externalClosedMessage(t.Status)
	case t.Status != model.TableOpen:
		message = externalClosedMessage(t.Status)
	case balanceDec.IsNegative():
		message = "当前有欠费，无法点餐"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"table_id":       t.ID,
		"is_member":      isMember,
		"table":          externalTableSummary(t, chat, rst, order),
		"restaurant":     map[string]any{"id": rst.ID, "name": rst.Name},
		"menu":           menu,
		"balance":        balance,
		"existing_order": externalOrderSummary(order),
		"can_order":      canOrder,
		"message":        message,
	})
}

func externalTableSummary(t *model.DiningTable, chat *model.Chat, rst *model.Restaurant, order *repo.UserTableOrder) map[string]any {
	out := map[string]any{
		"table_id":       t.ID,
		"name":           t.Name,
		"status":         string(t.Status),
		"status_label":   domain.StatusLabel(t.Status),
		"chat_id":        t.ChatID,
		"restaurant_id":  t.RestaurantID,
		"serve_date":     domain.TableServeDate(t).Format("2006-01-02"),
		"deadline":       t.Deadline.Format(time.RFC3339),
		"min_quantity":   t.MinQuantity,
		"total_quantity": t.TotalQuantity,
		"existing_order": externalOrderSummary(order),
	}
	if chat != nil {
		out["chat_name"] = chat.Title
	}
	if rst != nil {
		out["restaurant_name"] = rst.Name
	}
	return out
}

func externalOrderSummary(order *repo.UserTableOrder) any {
	if order == nil || order.TotalQty == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(order.Items))
	for _, it := range order.Items {
		items = append(items, map[string]any{
			"menu_item_id": it.MenuItemID,
			"name":         it.MenuItemName,
			"unit":         it.Unit,
			"qty":          it.Quantity,
			"unit_price":   it.Price.StringFixed(2),
			"line_total":   it.Price.Mul(decimalFromInt(it.Quantity)).StringFixed(2),
		})
	}
	orderedAt := ""
	if !order.OrderedAt.IsZero() {
		orderedAt = order.OrderedAt.Format(time.RFC3339)
	}
	return map[string]any{
		"items":        items,
		"total_qty":    order.TotalQty,
		"total_amount": order.TotalAmount.StringFixed(2),
		"ordered_at":   orderedAt,
	}
}

// externalClosedMessage mirrors the domain's status wording for read-only
// table detail responses.
func externalClosedMessage(status model.TableStatus) string {
	switch status {
	case model.TableOpen:
		return "已点餐，不能取消或重新点餐"
	case model.TableSucceeded:
		return "已截单，进入派餐流程，订单不可取消或更改"
	case model.TableOrderSent, model.TableSupplement, model.TableServing:
		return "已进入派餐时段，订单不可取消或更改"
	case model.TableOrganizerPaid:
		return "团主已代付，订单不可更改"
	case model.TableSettled:
		return "餐桌已结算，订单不可更改"
	case model.TableCancelled:
		return "餐桌已取消，不可更改"
	case model.TableFailed:
		return "拼团失败，不可更改"
	default:
		return "当前不可点餐或更改"
	}
}

func (s *Server) externalOrderResponse(res *domain.ExternalOrderResult) map[string]any {
	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, map[string]any{
			"menu_item_id": it.MenuItemID,
			"name":         it.MenuItemName,
			"unit":         it.Unit,
			"qty":          it.Quantity,
			"unit_price":   it.Price.StringFixed(2),
			"line_total":   it.Price.Mul(decimalFromInt(it.Quantity)).StringFixed(2),
		})
	}
	orderedAt := ""
	if !res.OrderedAt.IsZero() {
		orderedAt = res.OrderedAt.Format(time.RFC3339)
	}
	table := map[string]any{
		"id":           res.Table.ID,
		"name":         res.Table.Name,
		"status":       string(res.Table.Status),
		"status_label": domain.StatusLabel(res.Table.Status),
		"chat_id":      res.Table.ChatID,
		"serve_date":   domain.TableServeDate(res.Table).Format("2006-01-02"),
		"deadline":     res.Table.Deadline.Format(time.RFC3339),
	}
	return map[string]any{
		"ok":         true,
		"duplicate":  res.Duplicate,
		"can_order":  res.CanOrder,
		"message":    res.Message,
		"chat":       map[string]any{"id": res.Chat.ID, "name": res.Chat.Title},
		"table":      table,
		"restaurant": map[string]any{"id": res.Restaurant.ID, "name": res.Restaurant.Name},
		"balance":    res.Balance.StringFixed(2),
		"order": map[string]any{
			"items":        items,
			"total_qty":    res.TotalQty,
			"total_amount": res.TotalAmount.StringFixed(2),
			"ordered_at":   orderedAt,
		},
	}
}
