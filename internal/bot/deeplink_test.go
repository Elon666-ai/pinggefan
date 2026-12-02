package bot

import (
	"testing"
)

func TestStartPayloadForCommands(t *testing.T) {
	cases := map[string]string{
		"/mybalance": "balance",
		"/mybills":   "bills",
		"/mytx":      "tx",
		"/topup":     "topup",
		"/payto":     "payto",
		"/other":     "menu",
		"":           "menu",
	}
	for cmd, want := range cases {
		if got := startPayloadFor(cmd); got != want {
			t.Errorf("startPayloadFor(%q) = %q，期望 %q", cmd, got, want)
		}
	}
}

func TestCommandOf(t *testing.T) {
	cases := map[string]string{
		"/mybalance":            "/mybalance",
		"/topup gcash 500":      "/topup",
		"/mybalance@pingefan_bot": "/mybalance",
		"随便说点什么":                "",
		"":                      "",
	}
	for text, want := range cases {
		if got := commandOf(ctxWith(text)); got != want {
			t.Errorf("commandOf(%q) = %q，期望 %q", text, got, want)
		}
	}
}
