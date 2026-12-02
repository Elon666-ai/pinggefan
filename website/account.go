package website

import (
	"database/sql"
	"net/http"
	"time"

	"orderDishBot/internal/logx"
)

// handleMyAPITokenGet returns the caller's current API token. Tokens are stored
// server-side so the owner can view them again; leaking one is handled by
// rotating it here.
func (s *Server) handleMyAPITokenGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	t, err := s.db.GetUserAPIToken(u.ID)
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := map[string]any{
		"configured": true,
		"token":      t.Token,
		"created_at": t.CreatedAt.Format(time.RFC3339),
		"updated_at": t.UpdatedAt.Format(time.RFC3339),
	}
	if t.LastUsedAt != nil {
		out["last_used_at"] = t.LastUsedAt.Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleMyAPITokenCreate generates a new token, replacing any previous one.
func (s *Server) handleMyAPITokenCreate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	raw, err := newToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "生成 Token 失败"})
		return
	}
	token := "pgf_" + raw
	t, err := s.db.UpsertUserAPIToken(u.ID, token)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存 Token 失败"})
		return
	}
	logx.Info("生成 API Token", "user_id", u.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": true,
		"token":      t.Token,
		"created_at": t.CreatedAt.Format(time.RFC3339),
		"updated_at": t.UpdatedAt.Format(time.RFC3339),
	})
}

func (s *Server) handleMyAPITokenDelete(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	deleted, err := s.db.DeleteUserAPIToken(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "删除 Token 失败"})
		return
	}
	logx.Info("删除 API Token", "user_id", u.ID, "deleted", deleted)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}
