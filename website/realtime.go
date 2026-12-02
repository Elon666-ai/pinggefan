package website

import (
	"fmt"
	"net/http"
	"time"
)

// handleTableEvents streams table changes via Server-Sent Events. The client
// opens an EventSource; the server polls a cheap version token and pushes an
// "update" event only when the table's order lines actually change.
func (s *Server) handleTableEvents(w http.ResponseWriter, r *http.Request) {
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
	if _, ok := s.requireChatMember(w, r, t.ChatID, u.ID); !ok {
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "不支持流式响应"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	last := ""
	for {
		if v, err := s.db.TableVersion(tableID); err == nil && v != last {
			last = v
			fmt.Fprintf(w, "event: update\ndata: %s\n\n", v)
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			// heartbeat keeps proxies from closing an idle connection
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
