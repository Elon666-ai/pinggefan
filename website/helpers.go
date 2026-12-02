package website

import (
	"encoding/json"
	"io"
	"net/http"

	"orderDishBot/internal/model"
)

// decodeJSON reads a JSON request body with a size cap.
func decodeJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

// requireChatMember resolves the group and verifies the user belongs to it.
// The group leader always counts as a member.
func (s *Server) requireChatMember(w http.ResponseWriter, r *http.Request, chatID, userID int64) (*model.Chat, bool) {
	chat, err := s.db.GetChatByID(chatID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "团不存在"})
		return nil, false
	}
	if chat.LeaderUserID == userID {
		return chat, true
	}
	if ok, _ := s.db.IsChatMember(chatID, userID); ok {
		return chat, true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "你不是该团成员"})
	return nil, false
}

// requireGroupLeader verifies the user leads the group.
func (s *Server) requireGroupLeader(w http.ResponseWriter, r *http.Request, chatID, userID int64) (*model.Chat, bool) {
	chat, err := s.db.GetChatByID(chatID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "团不存在"})
		return nil, false
	}
	if chat.LeaderUserID != userID {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "只有团主可以执行此操作"})
		return nil, false
	}
	return chat, true
}

// parseID reads an int64 path parameter.
func parseID(r *http.Request, name string) (int64, bool) {
	v := r.PathValue(name)
	if v == "" {
		return 0, false
	}
	var n int64
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}
