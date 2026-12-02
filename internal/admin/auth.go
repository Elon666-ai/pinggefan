package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"orderDishBot/internal/tgauth"
)

const sessionCookie = "pgf_session"

// TelegramAuth holds the fields returned by the Telegram Login Widget.
type TelegramAuth struct {
	ID        int64
	FirstName string
	LastName  string
	Username  string
	AuthDate  int64
}

// verifyTelegramAuth validates the login payload signature as specified by
// https://core.telegram.org/widgets/login. The verification itself lives in
// internal/tgauth so the website shares the exact same implementation.
func verifyTelegramAuth(values map[string]string, botToken string) (*TelegramAuth, error) {
	a, err := tgauth.VerifyWidget(values, botToken)
	if err != nil {
		return nil, err
	}
	return &TelegramAuth{
		ID:        a.ID,
		FirstName: a.FirstName,
		LastName:  a.LastName,
		Username:  a.Username,
		AuthDate:  a.AuthDate,
	}, nil
}

// signSession issues a cookie value "<telegramID>.<hmac>" so the server can
// authenticate later requests without server-side session storage.
func (s *Server) signSession(telegramID int64) string {
	idStr := strconv.FormatInt(telegramID, 10)
	mac := hmac.New(sha256.New, []byte(s.cfg.Telegram.BotToken))
	mac.Write([]byte(idStr))
	return idStr + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) parseSession(cookieValue string) (int64, bool) {
	parts := strings.SplitN(cookieValue, ".", 2)
	if len(parts) != 2 {
		return 0, false
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.Telegram.BotToken))
	mac.Write([]byte(parts[0]))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[1])) {
		return 0, false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// currentTelegramID returns the logged-in user's telegram id, if any.
func (s *Server) currentTelegramID(r *http.Request) (int64, bool) {
	ck, err := r.Cookie(sessionCookie)
	if err != nil {
		return 0, false
	}
	return s.parseSession(ck.Value)
}
