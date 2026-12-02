package tgauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testToken = "123456:TEST-BOT-TOKEN"

func signWidget(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		if k != "hash" && values[k] != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values[k])
	}
	secret := sha256.Sum256([]byte(testToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(pairs, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyWidgetAcceptsValidPayload(t *testing.T) {
	values := map[string]string{
		"id":         "90001",
		"first_name": "测试",
		"username":   "tester",
		"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
	}
	values["hash"] = signWidget(values)

	a, err := VerifyWidget(values, testToken)
	if err != nil {
		t.Fatalf("合法载荷应通过校验: %v", err)
	}
	if a.ID != 90001 || a.Username != "tester" {
		t.Errorf("解析结果不符: %+v", a)
	}
}

func TestVerifyWidgetRejectsTamperedPayload(t *testing.T) {
	values := map[string]string{
		"id":        "90001",
		"auth_date": strconv.FormatInt(time.Now().Unix(), 10),
	}
	values["hash"] = signWidget(values)
	values["id"] = "90002" // 篡改

	if _, err := VerifyWidget(values, testToken); err == nil {
		t.Error("篡改后的载荷应校验失败")
	}
}

func TestVerifyWidgetRejectsStaleAuth(t *testing.T) {
	values := map[string]string{
		"id":        "90001",
		"auth_date": strconv.FormatInt(time.Now().Add(-48*time.Hour).Unix(), 10),
	}
	values["hash"] = signWidget(values)

	if _, err := VerifyWidget(values, testToken); err == nil {
		t.Error("过期载荷应被拒绝")
	}
}

func signWebApp(initData string) string {
	values, _ := url.ParseQuery(initData)
	keys := make([]string, 0, len(values))
	for k, v := range values {
		if k == "hash" || len(v) == 0 {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values.Get(k))
	}
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(testToken))
	mac := hmac.New(sha256.New, secretMAC.Sum(nil))
	mac.Write([]byte(strings.Join(pairs, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyWebAppAcceptsValidInitData(t *testing.T) {
	q := url.Values{}
	q.Set("auth_date", strconv.FormatInt(time.Now().Unix(), 10))
	q.Set("user", `{"id":70001,"first_name":"小明","username":"ming"}`)
	initData := q.Encode()
	initData += "&hash=" + signWebApp(initData)

	a, err := VerifyWebApp(initData, testToken)
	if err != nil {
		t.Fatalf("合法 initData 应通过校验: %v", err)
	}
	if a.ID != 70001 || a.FirstName != "小明" {
		t.Errorf("解析结果不符: %+v", a)
	}
}

func TestVerifyWebAppRejectsTamperedInitData(t *testing.T) {
	q := url.Values{}
	q.Set("auth_date", strconv.FormatInt(time.Now().Unix(), 10))
	q.Set("user", `{"id":70001,"first_name":"小明"}`)
	initData := q.Encode()
	hash := signWebApp(initData)
	// 篡改 user 后沿用旧 hash
	initData = strings.Replace(initData, "70001", "70002", 1) + "&hash=" + hash

	if _, err := VerifyWebApp(initData, testToken); err == nil {
		t.Error("篡改后的 initData 应校验失败")
	}
}
