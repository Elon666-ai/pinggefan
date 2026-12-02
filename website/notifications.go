package website

import (
	"net/http"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

// notifyGroupEvent queues a text message to a table's bound Telegram group via
// the outbox, so actions taken on the website are as visible in the group as
// the equivalent bot commands (/paid, /canceltable, /refund).
func (s *Server) notifyGroupEvent(chatID, tableID int64, kind, text string) {
	if chatID == 0 {
		return
	}
	chat, err := s.db.GetChatByID(chatID)
	if err != nil || chat.TelegramChatID == 0 {
		return
	}
	if _, err := s.db.Enqueue(&model.Notification{
		Channel: model.NotifyTelegramChat, TargetID: chat.TelegramChatID,
		Kind: kind, RefType: "table", RefID: tableID, Payload: text,
	}); err != nil {
		logx.Warn("群通知入队失败", "table_id", tableID, "kind", kind, "err", err.Error())
	}
}

// pushInApp records an in-app notification for a user (shown in the website's
// notification centre). Best-effort: failures are logged, never surfaced.
func (s *Server) pushInApp(userID int64, kind, text, refType string, refID int64) {
	if _, err := s.db.EnqueueInApp(userID, kind, text, refType, refID); err != nil {
		logx.Warn("站内通知写入失败", "user_id", userID, "kind", kind, "err", err.Error())
	}
}

// handleNotifications lists the current user's in-app notifications.
func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	list, err := s.db.ListInAppNotifications(u.ID, 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	unread, _ := s.db.CountUnreadInApp(u.ID)
	items := make([]map[string]any, 0, len(list))
	for _, n := range list {
		item := map[string]any{
			"id": n.ID, "kind": n.Kind, "text": n.Payload,
			"read": n.ReadAt != nil, "created_at": n.CreatedAt.Format("2006-01-02 15:04"),
		}
		if n.RefType == "table" && n.RefID != 0 {
			item["table_id"] = n.RefID
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread, "items": items})
}

// handleNotificationRead marks one notification read.
func (s *Server) handleNotificationRead(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	id, ok := parseID(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "通知 ID 无效"})
		return
	}
	if err := s.db.MarkInAppRead(u.ID, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleNotificationsReadAll marks all of the user's notifications read.
func (s *Server) handleNotificationsReadAll(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	if err := s.db.MarkAllInAppRead(u.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// notifyMemberEvent records an in-app notification AND queues a Telegram push
// when the member is reachable. Used for money-affecting events.
func (s *Server) notifyMemberEvent(userID int64, kind, text string) {
	s.pushInApp(userID, kind, text, "", 0)
	s.notifyMember(userID, text)
}
