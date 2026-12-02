package website

import (
	"net/http"
	"strings"
	"time"

	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// groupView is the JSON shape for a group in lists and details. Joining is by
// leader approval (from a table), so no invite code is exposed.
type groupView struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	TelegramChatID int64  `json:"telegram_chat_id"`
	LeaderUserID   int64  `json:"leader_user_id"`
	IsLeader       bool   `json:"is_leader"`
	CreatedAt      string `json:"created_at"`
}

func (s *Server) toGroupView(c *model.Chat, userID int64) groupView {
	return groupView{
		ID:             c.ID,
		Name:           c.Title,
		TelegramChatID: c.TelegramChatID,
		LeaderUserID:   c.LeaderUserID,
		IsLeader:       c.LeaderUserID == userID,
		CreatedAt:      c.CreatedAt.Format(time.RFC3339),
	}
}

// handleGroups lists the groups the current user belongs to.
func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	chats, err := s.db.ListChatsByUser(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]groupView, 0, len(chats))
	for i := range chats {
		out = append(out, s.toGroupView(&chats[i], u.ID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

// handleCreateGroup creates a group (团) and its first table (餐桌). The group
// name and table name are independent; the table name defaults to the next
// day's lunch (see domain.DefaultTableName) when not given. An optional
// Telegram group can be bound at creation; if given, that group is adopted
// (the creator becomes its leader) and a notification with the table number
// is posted there.
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Name             string `json:"name"`
		TableName        string `json:"table_name"`
		TelegramChatID   int64  `json:"telegram_chat_id"`
		RestaurantID     int64  `json:"restaurant_id"`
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
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写团名"})
		return
	}
	tableName := strings.TrimSpace(body.TableName) // 空则用默认「次日午餐」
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
	restaurant, err := s.db.GetRestaurant(body.RestaurantID)
	if err != nil || restaurant.OwnerUserID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择已认领的餐馆"})
		return
	}

	// 解析/创建团：选了 TG 群就复用它（创建者成为团主），否则建平台团。
	var chat *model.Chat
	if body.TelegramChatID != 0 {
		chat, err = s.db.GetOrCreateChat(body.TelegramChatID, name)
		if err != nil {
			logx.Error("绑定 TG 群失败", "tg_chat_id", body.TelegramChatID, "err", err.Error())
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "绑定群失败"})
			return
		}
		if err := s.db.RebindChatLeaderAndMember(chat.ID, u.ID); err != nil {
			logx.Warn("记录团主成员关系失败", "chat_id", chat.ID, "err", err.Error())
		}
	} else {
		chat, err = s.db.CreatePlatformChat(name, u.ID, u.ID, "")
		if err != nil {
			logx.Error("创建团失败", "leader_id", u.ID, "name", name, "err", err.Error())
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建团失败"})
			return
		}
	}
	if chat == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建团失败"})
		return
	}

	// 复用的群若曾被删除（归档），这里恢复为 active
	if err := s.db.SetChatStatus(chat.ID, "active"); err != nil {
		logx.Warn("恢复团状态失败", "chat_id", chat.ID, "err", err.Error())
	}

	// 团名与桌名相互独立：团名写团，桌名写桌（默认「次日午餐」，由 OpenTable 兜底）。
	if err := s.db.UpdateChatTitle(chat.ID, name); err != nil {
		logx.Warn("更新团名失败", "chat_id", chat.ID, "err", err.Error())
	}
	_ = s.db.GrantRole(u.ID, model.RoleLeader)

	t, err := s.svc.OpenTable(domain.OpenTableInput{
		ChatID:                  chat.ID,
		LeaderUserID:            u.ID,
		RestaurantID:            restaurant.ID,
		Name:                    tableName, // 空则用默认「次日午餐」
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

	if fresh, ferr := s.db.GetChatByID(chat.ID); ferr == nil {
		chat = fresh
	}
	// 创建成功后向绑定的 TG 群发开桌公告并置顶（与 bot /opentable 一致）
	s.announceTableOpen(t)

	logx.Info("网站创建团",
		"chat_id", chat.ID, "table_id", t.ID, "leader_id", u.ID,
		"name", name, "tg_chat_id", chat.TelegramChatID)

	writeJSON(w, http.StatusOK, map[string]any{
		"group": s.toGroupView(chat, u.ID),
		"table": s.toTableView(t),
	})
}

// handleRenameGroup renames a group only; table names are independent.
func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团 ID 无效"})
		return
	}
	if _, ok := s.requireGroupLeader(w, r, id, u.ID); !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写团名"})
		return
	}
	if err := s.db.UpdateChatTitle(id, name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "改名失败"})
		return
	}
	logx.Info("团改名", "chat_id", id, "leader_id", u.ID, "name", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// handleDeleteGroup removes a group whose round(s) are all cancelled: its
// cancelled tables are soft-deleted (hidden everywhere, records kept) and the
// group is archived so it leaves the user's list. A group with a live round is
// refused so an active round can never be removed by accident.
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团 ID 无效"})
		return
	}
	if _, ok := s.requireGroupLeader(w, r, id, u.ID); !ok {
		return
	}
	list, err := s.db.ListTablesByChat(id, 1000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	for _, t := range list {
		if t.Status != model.TableCancelled {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "只能删除已取消的团桌"})
			return
		}
	}
	deleted, err := s.db.SoftDeleteCancelledTablesByChat(id)
	if err != nil {
		logx.Error("删除团桌失败", "chat_id", id, "err", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "删除失败"})
		return
	}
	if err := s.db.SetChatStatus(id, "archived"); err != nil {
		logx.Warn("归档团失败", "chat_id", id, "err", err.Error())
	}
	logx.Info("删除已取消团桌", "chat_id", id, "leader_id", u.ID, "tables", deleted)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tables": deleted})
}

// handleLeaderTemplate returns the caller's default delivery info, so the
// website can prefill the create-group / open-table forms (parity with the
// bot's /mytemplate).
func (s *Server) handleLeaderTemplate(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	out := map[string]any{
		"delivery_address": "", "delivery_time": "",
		"contact_name": "", "contact_phone": "", "contact_time": "",
	}
	if tpl, err := s.db.GetLeaderTemplate(u.ID); err == nil && tpl != nil {
		out["delivery_address"] = tpl.DeliveryAddress
		out["delivery_time"] = tpl.DeliveryTime
		out["contact_name"] = tpl.ContactName
		out["contact_phone"] = tpl.ContactPhone
		out["contact_time"] = tpl.ContactTime
	}
	writeJSON(w, http.StatusOK, out)
}

// handleTelegramGroups lists every Telegram group the bot is in, for the
// "bind a group" picker when creating a 团.
func (s *Server) handleTelegramGroups(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireSession(w, r); !ok {
		return
	}
	list, err := s.db.ListTelegramChats()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		out = append(out, map[string]any{
			"telegram_chat_id": c.TelegramChatID, "title": c.Title, "chat_id": c.ID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

type groupMemberView struct {
	UserID      int64  `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	JoinedAt    string `json:"joined_at"`
}

// handleGroupDetail returns a group with its members and tables.
func (s *Server) handleGroupDetail(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团 ID 无效"})
		return
	}
	chat, ok := s.requireChatMember(w, r, id, u.ID)
	if !ok {
		return
	}

	members := []groupMemberView{}
	if list, err := s.db.ListChatMembers(id); err == nil {
		for _, m := range list {
			members = append(members, groupMemberView{
				UserID: m.UserID, DisplayName: m.DisplayName, Role: m.Role,
				JoinedAt: m.JoinedAt.Format(time.RFC3339),
			})
		}
	}

	// 一个团可有多张餐桌（历史轮次）；这里列出全部未删除的桌
	tables := []tableView{}
	if list, err := s.db.ListTablesByChat(id, 100); err == nil {
		for i := range list {
			tables = append(tables, s.toTableView(&list[i]))
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"group":   s.toGroupView(chat, u.ID),
		"members": members,
		"tables":  tables,
	})
}

// handleGroupTables lists only the group's tables.
func (s *Server) handleGroupTables(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "团 ID 无效"})
		return
	}
	if _, ok := s.requireChatMember(w, r, id, u.ID); !ok {
		return
	}
	list, err := s.db.ListTablesByChat(id, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]tableView, 0, len(list))
	for i := range list {
		out = append(out, s.toTableView(&list[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": out})
}
