package website

import (
	"net/http"
	"time"

	"orderDishBot/internal/model"
)

// restaurantBrief is a claimed restaurant in the member-facing list.
type restaurantBrief struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Address      string `json:"address"`
	Phone        string `json:"phone"`
	OrderContact string `json:"order_contact"`
	OpenTables   int    `json:"open_tables"`
}

// restaurantTableRow is a discoverable ongoing table on a restaurant page.
type restaurantTableRow struct {
	tableView
	IsMember   bool   `json:"is_member"`
	IsLeader   bool   `json:"is_leader"`
	JoinStatus string `json:"join_status"`
}

// handleRestaurantList lists claimed restaurants. Members use it to browse
// menus and ongoing group-buys; leaders also use it when opening a table.
func (s *Server) handleRestaurantList(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireSession(w, r); !ok {
		return
	}
	list, err := s.db.ListClaimedRestaurants()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]restaurantBrief, 0, len(list))
	for _, rst := range list {
		b := restaurantBrief{ID: rst.ID, Name: rst.Name, Address: rst.Address,
			Phone: rst.Phone, OrderContact: rst.OrderContact}
		if n, err := s.db.CountOpenTablesByRestaurant(rst.ID); err == nil {
			b.OpenTables = n
		}
		out = append(out, b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restaurants": out})
}

// handleRestaurantDetail shows a restaurant's menu plus the ongoing tables
// that belong to the caller's own groups (so members can jump straight into
// ordering without seeing other groups' rounds).
func (s *Server) handleRestaurantDetail(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "餐馆 ID 无效"})
		return
	}
	rst, err := s.db.GetRestaurant(id)
	if err != nil || rst.OwnerUserID == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "餐馆不存在或未认领"})
		return
	}

	menu := []menuItemView{}
	if items, err := s.db.ListMenuItems(rst.ID); err == nil {
		for _, it := range items {
			menu = append(menu, menuItemView{
				ID: it.ID, Seq: it.Seq, Name: it.Name,
				Price: it.Price.StringFixed(2), Unit: it.Unit,
			})
		}
	}

	// 展示该餐馆所有仍在拼团的餐桌（平台内可发现）；是否已加入由
	// is_member / join_status 标示，未加入者可申请、等待团主同意。
	tables := []restaurantTableRow{}
	if list, err := s.db.ListTablesByRestaurant(rst.ID, 50); err == nil {
		for i := range list {
			t := &list[i]
			if t.Status != model.TableOpen {
				continue
			}
			isLeader, isMember, joinStatus := s.tableMembership(t, u.ID)
			tables = append(tables, restaurantTableRow{
				tableView: s.toTableView(t),
				IsMember:  isMember, IsLeader: isLeader, JoinStatus: joinStatus,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"restaurant": map[string]any{
			"id": rst.ID, "name": rst.Name, "address": rst.Address,
			"phone": rst.Phone, "order_contact": rst.OrderContact,
		},
		"menu":   menu,
		"tables": tables,
		"now":    time.Now().Format(time.RFC3339),
	})
}
