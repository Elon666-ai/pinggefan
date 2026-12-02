package bot

import (
	"strings"
	"testing"
	"time"
)

func TestHumanizeUntil(t *testing.T) {
	now := time.Now()
	cases := []struct {
		deadline time.Time
		contains string
	}{
		{now.Add(-time.Minute), "已到时间"},
		{now.Add(30 * time.Second), "不到 1 分钟"},
		{now.Add(25 * time.Minute), "还剩 25 分钟"},
		{now.Add(2*time.Hour + 30*time.Minute), "还剩 2 小时"},
	}
	for _, c := range cases {
		got := humanizeUntil(c.deadline)
		if !strings.Contains(got, c.contains) {
			t.Errorf("humanizeUntil(%v) = %q，应含 %q", c.deadline.Sub(now), got, c.contains)
		}
	}
}
