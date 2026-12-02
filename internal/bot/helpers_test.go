package bot

import (
	"regexp"
	"testing"

	tele "gopkg.in/telebot.v3"
)

// telebotCmdRx mirrors the command regex in telebot v3.3.8 (bot.go), so tests
// reproduce exactly what the library hands our handlers.
var telebotCmdRx = regexp.MustCompile(`^(/\w+)(@(\w+))?(\s|$)(.+)?`)

// fakeContext is a minimal tele.Context stub exposing only what payloadOf needs.
type fakeContext struct {
	tele.Context
	msg *tele.Message
	cb  *tele.Callback
}

func (f *fakeContext) Message() *tele.Message   { return f.msg }
func (f *fakeContext) Text() string             { return f.msg.Text }
func (f *fakeContext) Callback() *tele.Callback { return f.cb }

// ctxWith simulates what telebot hands us: it applies the same regex telebot
// uses, so a payload that regex can't extract stays empty — exactly the
// production failure we're fixing.
func ctxWith(text string) *fakeContext {
	m := &tele.Message{Text: text}
	if match := telebotCmdRx.FindAllStringSubmatch(text, -1); match != nil {
		m.Payload = match[0][5]
	}
	return &fakeContext{msg: m}
}

func TestPayloadOfASCIISpace(t *testing.T) {
	cases := map[string]string{
		"/newrestaurant 回家湘": "回家湘",
		"/claimlink 1":       "1",
		"/cancel 红烧肉":        "红烧肉",
		"/topup gcash 500":   "gcash 500",
	}
	for input, want := range cases {
		if got := payloadOf(ctxWith(input)); got != want {
			t.Errorf("payloadOf(%q) = %q，期望 %q", input, got, want)
		}
	}
}

// 中文输入法常插入全角空格 U+3000 或不换行空格 U+00A0，
// telebot 的 `\s` 只认 ASCII 空白，会导致 payload 丢失。
func TestPayloadOfUnicodeSpace(t *testing.T) {
	cases := map[string]string{
		"/newrestaurant\u3000回家湘": "回家湘", // 全角空格
		"/newrestaurant\u00a0回家湘": "回家湘", // 不换行空格
		"/claimlink\u30001":       "1",
		"/topup\u3000gcash 500":   "gcash 500",
	}
	for input, want := range cases {
		got := payloadOf(ctxWith(input))
		if got != want {
			t.Errorf("payloadOf(%q) = %q，期望 %q（Unicode 空格应被正确处理）", input, got, want)
		}
	}
}

// 用户照抄用法提示里的尖括号是很常见的操作
func TestPayloadOfStripsBrackets(t *testing.T) {
	cases := map[string]string{
		"/newrestaurant <回家湘>": "回家湘",
		"/newrestaurant 《回家湘》": "回家湘",
		"/newrestaurant ＜回家湘＞": "回家湘",
		"/claimlink <1>":       "1",
		// 内容里本身含尖括号不应被误伤
		"/newrestaurant a<b>c": "a<b>c",
		"/newrestaurant <>":    "<>",
	}
	for input, want := range cases {
		if got := payloadOf(ctxWith(input)); got != want {
			t.Errorf("payloadOf(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestPayloadOfEmpty(t *testing.T) {
	for _, input := range []string{"/newrestaurant", "/claimlink", "/start", ""} {
		if got := payloadOf(ctxWith(input)); got != "" {
			t.Errorf("payloadOf(%q) 应为空，实际 %q", input, got)
		}
	}
}

func TestPayloadFields(t *testing.T) {
	cases := []struct {
		input string
		want  []string
	}{
		{"/topup gcash 500", []string{"gcash", "500"}},
		{"/topup\u3000gcash\u3000500", []string{"gcash", "500"}}, // 全角空格
		{"/rejecttopup 3 金额不符", []string{"3", "金额不符"}},
		{"/topup", nil},
	}
	for _, c := range cases {
		got := payloadFields(ctxWith(c.input))
		if len(got) != len(c.want) {
			t.Errorf("payloadFields(%q) = %v，期望 %v", c.input, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("payloadFields(%q)[%d] = %q，期望 %q", c.input, i, got[i], c.want[i])
			}
		}
	}
}

// 按钮回调复用命令处理函数，但没有命令行。若照常解析，被点击的那条消息
// （开桌公告、菜单正文）会被当成参数，/combo 这类带参命令便会误判。
func TestPayloadOfCallbackHasNoArguments(t *testing.T) {
	texts := []string{
		"🍚 开桌成功！#12\n\n餐桌：8-28 张三的午餐桌",
		"【回家湘】菜单\n1. 红烧肉 38.00/份",
		"/combo 下周",
	}
	for _, text := range texts {
		c := ctxWith(text)
		c.cb = &tele.Callback{Unique: btnCombo}
		if got := payloadOf(c); got != "" {
			t.Errorf("回调消息 %q 的 payload 应为空，实际 %q", text, got)
		}
	}
}

func TestNormalizeSpaces(t *testing.T) {
	if got := normalizeSpaces("a\u3000b\u00a0c"); got != "a b c" {
		t.Errorf("normalizeSpaces 应把 Unicode 空格转为普通空格，实际 %q", got)
	}
}

func TestParseOrderLineWithUnicodeSpace(t *testing.T) {
	// 群内点餐同样可能带全角空格
	ident, qty, ok := parseOrderLine(normalizeSpaces("1\u30002"))
	if !ok || ident != "1" || qty != 2 {
		t.Errorf("全角空格的点餐应能解析，实际 ident=%q qty=%d ok=%v", ident, qty, ok)
	}
}
