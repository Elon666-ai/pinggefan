// Package tgauth verifies Telegram-issued login payloads: the Login Widget
// (browser) and Mini App initData (in-Telegram). Both are HMAC-SHA256 signed
// with the bot token, per https://core.telegram.org/widgets/login and
// https://core.telegram.org/bots/webapps — the only difference is the secret
// derivation and the field layout.
package tgauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Auth is the identity carried by either login path.
type Auth struct {
	ID        int64
	FirstName string
	LastName  string
	Username  string
	AuthDate  int64
}

// DisplayName returns a human-friendly name, falling back to the username.
func (a *Auth) DisplayName() string {
	name := strings.TrimSpace(a.FirstName + " " + a.LastName)
	if name == "" {
		name = a.Username
	}
	return name
}

// VerifyWidget validates the payload posted by the Telegram Login Widget. The
// secret key is SHA256(bot token) and the check string is the sorted "k=v"
// fields joined by newlines.
func VerifyWidget(values map[string]string, botToken string) (*Auth, error) {
	hash := values["hash"]
	if hash == "" {
		return nil, fmt.Errorf("missing hash")
	}

	keys := make([]string, 0, len(values))
	for k := range values {
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values[k])
	}
	checkString := strings.Join(pairs, "\n")

	secret := sha256.Sum256([]byte(botToken))
	if !hmacEqualHex(secret[:], checkString, hash) {
		return nil, fmt.Errorf("签名校验失败")
	}

	authDate, _ := strconv.ParseInt(values["auth_date"], 10, 64)
	if !freshAuthDate(authDate) {
		return nil, fmt.Errorf("登录已过期，请重新登录")
	}

	id, err := strconv.ParseInt(values["id"], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid id")
	}
	return &Auth{
		ID:        id,
		FirstName: values["first_name"],
		LastName:  values["last_name"],
		Username:  values["username"],
		AuthDate:  authDate,
	}, nil
}

// VerifyWebApp validates the initData string from a Telegram Mini App. The
// secret key is HMAC_SHA256(key="WebAppData", data=bot token).
func VerifyWebApp(initData, botToken string) (*Auth, error) {
	values, err := url.ParseQuery(initData)
	if err != nil {
		return nil, fmt.Errorf("initData 解析失败")
	}
	hash := values.Get("hash")
	if hash == "" {
		return nil, fmt.Errorf("missing hash")
	}

	pairs := make([]string, 0, len(values))
	for k, v := range values {
		if k == "hash" || len(v) == 0 {
			continue
		}
		pairs = append(pairs, k+"="+v[0])
	}
	sort.Strings(pairs)
	checkString := strings.Join(pairs, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secret := secretMAC.Sum(nil)
	if !hmacEqualHex(secret, checkString, hash) {
		return nil, fmt.Errorf("签名校验失败")
	}

	authDate, _ := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if !freshAuthDate(authDate) {
		return nil, fmt.Errorf("登录已过期，请重新登录")
	}

	var u struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	if raw := values.Get("user"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			return nil, fmt.Errorf("用户信息解析失败")
		}
	}
	if u.ID == 0 {
		return nil, fmt.Errorf("initData 缺少用户信息")
	}
	return &Auth{
		ID:        u.ID,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		Username:  u.Username,
		AuthDate:  authDate,
	}, nil
}

func hmacEqualHex(secret []byte, message, expectedHex string) bool {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(message))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(expectedHex))
}

// freshAuthDate accepts a payload no older than 24h.
func freshAuthDate(authDate int64) bool {
	if authDate == 0 {
		return false
	}
	return time.Since(time.Unix(authDate, 0)) <= 24*time.Hour
}
