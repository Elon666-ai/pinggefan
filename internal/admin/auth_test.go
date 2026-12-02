package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"orderDishBot/internal/config"
)

const testToken = "123456:TEST-TOKEN"

// signFixture builds a valid Telegram Login Widget payload for testing.
func signFixture(values map[string]string) map[string]string {
	return signFixtureWith(testToken, values)
}

// signFixtureWith signs a payload with an arbitrary bot token, mirroring the
// algorithm Telegram uses for the Login Widget.
func signFixtureWith(token string, values map[string]string) map[string]string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values[k])
	}
	secret := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(pairs, "\n")))

	out := map[string]string{}
	for k, v := range values {
		out[k] = v
	}
	out["hash"] = hex.EncodeToString(mac.Sum(nil))
	return out
}

func TestVerifyTelegramAuthValid(t *testing.T) {
	payload := signFixture(map[string]string{
		"id":         "42",
		"first_name": "Test",
		"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
	})

	auth, err := verifyTelegramAuth(payload, testToken)
	if err != nil {
		t.Fatalf("expected valid auth, got error: %v", err)
	}
	if auth.ID != 42 {
		t.Errorf("expected id 42, got %d", auth.ID)
	}
}

func TestVerifyTelegramAuthTamperedHash(t *testing.T) {
	payload := signFixture(map[string]string{
		"id":        "42",
		"auth_date": strconv.FormatInt(time.Now().Unix(), 10),
	})
	payload["id"] = "999" // tamper after signing

	if _, err := verifyTelegramAuth(payload, testToken); err == nil {
		t.Fatal("expected signature verification to fail for tampered payload")
	}
}

func TestVerifyTelegramAuthExpired(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour).Unix()
	payload := signFixture(map[string]string{
		"id":        "42",
		"auth_date": strconv.FormatInt(old, 10),
	})

	if _, err := verifyTelegramAuth(payload, testToken); err == nil {
		t.Fatal("expected expired auth to be rejected")
	}
}

func TestSessionRoundTrip(t *testing.T) {
	s := &Server{cfg: &config.Config{Telegram: config.Telegram{BotToken: testToken}}}
	cookie := s.signSession(12345)

	id, ok := s.parseSession(cookie)
	if !ok || id != 12345 {
		t.Fatalf("expected round-trip 12345, got %d (ok=%v)", id, ok)
	}

	if _, ok := s.parseSession("12345.deadbeef"); ok {
		t.Fatal("expected forged session cookie to be rejected")
	}
}
