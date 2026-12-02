package website

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// ownedRestaurants lists the claimed restaurants the user owns. A user may own
// more than one.
func (s *Server) ownedRestaurants(u *model.User) []model.Restaurant {
	list, err := s.db.ListRestaurantsByOwner(u.ID)
	if err != nil {
		return nil
	}
	return list
}

// isPlatformAdmin reports whether the user may manage any restaurant's menu.
func (s *Server) isPlatformAdmin(u *model.User) bool {
	return u != nil && s.cfg.IsAdmin(u.TelegramUserID)
}

func (s *Server) ownedRestaurantSet(u *model.User) map[int64]bool {
	set := map[int64]bool{}
	for _, r := range s.ownedRestaurants(u) {
		set[r.ID] = true
	}
	return set
}

// resolveOwnedRestaurant picks which of the user's restaurants a request
// targets, via ?restaurant_id (or form field), defaulting to the first.
func (s *Server) resolveOwnedRestaurant(w http.ResponseWriter, r *http.Request, u *model.User) (*model.Restaurant, bool) {
	isAdmin := s.isPlatformAdmin(u)
	list := s.ownedRestaurants(u)
	if isAdmin && len(list) == 0 {
		list, _ = s.db.ListRestaurants()
	}
	if len(list) == 0 && !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "您还不是店主，或名下没有餐馆"})
		return nil, false
	}
	raw := strings.TrimSpace(r.URL.Query().Get("restaurant_id"))
	if raw == "" {
		raw = strings.TrimSpace(r.FormValue("restaurant_id"))
	}
	if raw != "" {
		rid, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐馆 ID 无效"})
			return nil, false
		}
		if isAdmin {
			rst, err := s.db.GetRestaurant(rid)
			if err != nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐馆不存在"})
				return nil, false
			}
			return rst, true
		}
		for i := range list {
			if list[i].ID == rid {
				return &list[i], true
			}
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权管理该餐馆"})
		return nil, false
	}
	if len(list) == 0 {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "平台暂无餐馆"})
		return nil, false
	}
	return &list[0], true
}

type ownerRestaurantView struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Address      string `json:"address"`
	Phone        string `json:"phone"`
	OrderContact string `json:"order_contact"`
	MenuCount    int    `json:"menu_count"`
	OpenTables   int    `json:"open_tables"`
	ActiveTables int    `json:"active_tables"`
}

// handleOwnerRestaurants lists the restaurants the caller owns.
func (s *Server) handleOwnerRestaurants(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	list := s.ownedRestaurants(u)
	if s.isPlatformAdmin(u) {
		list, _ = s.db.ListRestaurants()
	}
	if len(list) == 0 {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "您还不是店主，或名下没有餐馆"})
		return
	}
	out := make([]ownerRestaurantView, 0, len(list))
	for i := range list {
		rst := &list[i]
		v := ownerRestaurantView{ID: rst.ID, Name: rst.Name, Address: rst.Address,
			Phone: rst.Phone, OrderContact: rst.OrderContact}
		if items, err := s.db.ListMenuItems(rst.ID); err == nil {
			v.MenuCount = len(items)
		}
		v.OpenTables, _ = s.db.CountOpenTablesByRestaurant(rst.ID)
		v.ActiveTables, _ = s.db.CountActiveTablesByRestaurant(rst.ID)
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restaurants": out})
}

// handleOwnerSaveContact lets a shop owner set or clear their restaurant's
// ordering contact shown after a successful group-buy.
func (s *Server) handleOwnerSaveContact(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var body struct {
		RestaurantID int64  `json:"restaurant_id"`
		OrderContact string `json:"order_contact"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	isAdmin := s.isPlatformAdmin(u)
	list := s.ownedRestaurants(u)
	if len(list) == 0 && !isAdmin {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "您还不是店主，或名下没有餐馆"})
		return
	}
	var target *model.Restaurant
	if body.RestaurantID == 0 {
		if len(list) > 0 {
			target = &list[0]
		} else {
			all, _ := s.db.ListRestaurants()
			if len(all) == 0 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "平台暂无餐馆"})
				return
			}
			target = &all[0]
		}
	} else if isAdmin {
		rst, err := s.db.GetRestaurant(body.RestaurantID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐馆不存在"})
			return
		}
		target = rst
	} else {
		found := false
		for i := range list {
			if list[i].ID == body.RestaurantID {
				target = &list[i]
				found = true
				break
			}
		}
		if !found {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权管理该餐馆"})
			return
		}
	}
	contact := strings.TrimSpace(body.OrderContact)
	if contact == "-" {
		contact = ""
	}
	if contact != "" && !strings.HasPrefix(contact, "@") {
		contact = "@" + contact
	}
	if len(contact) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "下单联络人过长"})
		return
	}
	if err := s.db.SetRestaurantOrderContact(target.ID, contact); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	logx.Info("店主更新下单联络人", "restaurant_id", target.ID, "user_id", u.ID, "contact", contact)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order_contact": contact})
}

type ownerMenuItem struct {
	ID     int64  `json:"id"`
	Seq    int64  `json:"seq"`
	Name   string `json:"name"`
	Price  string `json:"price"`
	Unit   string `json:"unit"`
	Active bool   `json:"active"`
}

// handleOwnerMenu lists active and inactive menu items of one owned restaurant.
func (s *Server) handleOwnerMenu(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	rst, ok := s.resolveOwnedRestaurant(w, r, u)
	if !ok {
		return
	}
	items := []ownerMenuItem{}
	if list, err := s.db.ListMenuItems(rst.ID); err == nil {
		for _, it := range list {
			items = append(items, ownerMenuItem{ID: it.ID, Seq: it.Seq, Name: it.Name,
				Price: it.Price.StringFixed(2), Unit: it.Unit, Active: true})
		}
	}
	if list, err := s.db.ListInactiveMenuItems(rst.ID); err == nil {
		for _, it := range list {
			items = append(items, ownerMenuItem{ID: it.ID, Seq: it.Seq, Name: it.Name,
				Price: it.Price.StringFixed(2), Unit: it.Unit, Active: false})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"restaurant_id": rst.ID, "items": items})
}

func (s *Server) handleOwnerAddItem(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	rst, ok := s.resolveOwnedRestaurant(w, r, u)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Price string `json:"price"`
		Unit  string `json:"unit"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	name := strings.TrimSpace(body.Name)
	price, perr := decimal.NewFromString(strings.TrimSpace(body.Price))
	if name == "" || perr != nil || price.IsNegative() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写正确的菜名与价格"})
		return
	}
	unit := strings.TrimSpace(body.Unit)
	if unit == "" {
		unit = "份"
	}
	id, err := s.db.AddMenuItem(rst.ID, name, price, unit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "添加失败"})
		return
	}
	logx.Info("店主新增菜品", "restaurant_id", rst.ID, "menu_item_id", id, "name", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

// ownedItem loads a menu item and verifies the caller owns its restaurant.
func (s *Server) ownedItem(w http.ResponseWriter, r *http.Request, u *model.User) (*model.MenuItem, bool) {
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "菜品 ID 无效"})
		return nil, false
	}
	item, err := s.db.GetMenuItem(id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "菜品不存在"})
		return nil, false
	}
	if !s.isPlatformAdmin(u) && !s.ownedRestaurantSet(u)[item.RestaurantID] {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权管理该菜品"})
		return nil, false
	}
	return item, true
}

func (s *Server) handleOwnerUpdateItem(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	item, ok := s.ownedItem(w, r, u)
	if !ok {
		return
	}
	var body struct {
		Name  string `json:"name"`
		Price string `json:"price"`
		Unit  string `json:"unit"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	name := strings.TrimSpace(body.Name)
	price, perr := decimal.NewFromString(strings.TrimSpace(body.Price))
	if name == "" || perr != nil || price.IsNegative() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写正确的菜名与价格"})
		return
	}
	unit := strings.TrimSpace(body.Unit)
	if unit == "" {
		unit = item.Unit
	}
	if err := s.db.UpdateMenuItem(item.ID, name, price, unit); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOwnerDeactivateItem(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	item, ok := s.ownedItem(w, r, u)
	if !ok {
		return
	}
	if err := s.db.DeactivateMenuItem(item.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "下架失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOwnerRestoreItem(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	item, ok := s.ownedItem(w, r, u)
	if !ok {
		return
	}
	if err := s.db.ReactivateMenuItem(item.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "上架失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ownerTableRow is a restaurant table with live progress.
type ownerTableRow struct {
	tableView
	Quantity  int64  `json:"quantity"`
	Amount    string `json:"amount"`
	Persons   int    `json:"persons"`
	Remaining int64  `json:"remaining"`
}

func (s *Server) ownerTableRows(restaurantID int64, limit int) []ownerTableRow {
	out := []ownerTableRow{}
	list, err := s.db.ListTablesByRestaurant(restaurantID, limit)
	if err != nil {
		return out
	}
	for i := range list {
		t := &list[i]
		row := ownerTableRow{tableView: s.toTableView(t)}
		if items, err := s.db.ListTableItems(t.ID); err == nil {
			_, persons, total, qty := domain.BuildSummary(items)
			row.Quantity = qty
			row.Amount = total.StringFixed(2)
			row.Persons = len(persons)
			if r := t.MinQuantity - qty; r > 0 {
				row.Remaining = r
			}
		}
		out = append(out, row)
	}
	return out
}

// handleOwnerTables lists the selected restaurant's tables with progress.
func (s *Server) handleOwnerTables(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	rst, ok := s.resolveOwnedRestaurant(w, r, u)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"restaurant_id": rst.ID, "tables": s.ownerTableRows(rst.ID, 50)})
}

// handleOwnerTableDetail shows a restaurant table's full order breakdown.
func (s *Server) handleOwnerTableDetail(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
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
	if !s.ownedRestaurantSet(u)[t.RestaurantID] {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "无权查看该餐桌"})
		return
	}
	rst, _ := s.db.GetRestaurant(t.RestaurantID)

	summary := tableSummaryView{Persons: []personView{}, Dishes: []dishTotalView{}}
	if items, err := s.db.ListTableItems(t.ID); err == nil {
		dishes, persons, total, qty := domain.BuildSummary(items)
		summary.Quantity = qty
		summary.GrandTotal = total.StringFixed(2)
		for _, p := range persons {
			summary.Persons = append(summary.Persons, personView{
				UserID: p.UserID, DisplayName: p.DisplayName, Total: p.Total.StringFixed(2),
			})
		}
		for _, d := range dishes {
			summary.Dishes = append(summary.Dishes, dishTotalView{
				Name: d.Name, Unit: d.Unit, Quantity: d.Quantity,
				Amount: d.Price.Mul(decimal.NewFromInt(d.Quantity)).StringFixed(2),
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"table":      s.toTableView(t),
		"restaurant": map[string]any{"id": t.RestaurantID, "name": rst.Name},
		"summary":    summary,
	})
}
