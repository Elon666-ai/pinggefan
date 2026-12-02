package website

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"orderDishBot/internal/model"
)

const (
	sessionCookie = "pgf_web"
	csrfCookie    = "pgf_csrf"
)

// newToken returns a 256-bit random hex token.
func newToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// secureCookies only enables the Secure flag when the public URL is HTTPS, so
// local http development still works.
func (s *Server) secureCookies() bool {
	return strings.HasPrefix(strings.ToLower(s.cfg.Admin.BaseURL), "https://")
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
		MaxAge: int(ttl.Seconds()),
	})
}

// setCSRFCookie exposes the double-submit CSRF token to the SPA. It is
// intentionally readable by script (not HttpOnly).
func (s *Server) setCSRFCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: token, Path: "/",
		HttpOnly: false, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
		MaxAge: int(ttl.Seconds()),
	})
}

func (s *Server) clearAuthCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: "", Path: "/", MaxAge: -1})
}

// currentSession resolves the session cookie to a live session and user,
// expiring stale rows on the way.
func (s *Server) currentSession(r *http.Request) (*model.WebSession, *model.User, bool) {
	ck, err := r.Cookie(sessionCookie)
	if err != nil || ck.Value == "" {
		return nil, nil, false
	}
	sess, err := s.db.GetWebSessionByTokenHash(hashToken(ck.Value))
	if err != nil {
		return nil, nil, false
	}
	if time.Now().After(sess.ExpiresAt) {
		_ = s.db.DeleteWebSession(sess.ID)
		return nil, nil, false
	}
	u, err := s.db.GetUser(sess.UserID)
	if err != nil {
		return nil, nil, false
	}
	_ = s.db.TouchWebSession(sess.ID)
	return sess, u, true
}

func (s *Server) requireSession(w http.ResponseWriter, r *http.Request) (*model.WebSession, *model.User, bool) {
	sess, u, ok := s.currentSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "未登录"})
		return nil, nil, false
	}
	return sess, u, true
}

// checkCSRF enforces double-submit token equality (header == cookie) for
// state-changing requests.
func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	ck, err := r.Cookie(csrfCookie)
	if err != nil || ck.Value == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "缺少 CSRF 令牌"})
		return false
	}
	if hdr := r.Header.Get("X-CSRF-Token"); hdr == "" || hdr != ck.Value {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF 令牌不匹配"})
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	return r.RemoteAddr
}
