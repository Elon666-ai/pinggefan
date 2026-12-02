package notify

import (
	"os"
	"testing"
	"time"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// Backoff must grow from InitialInterval, double each step, and cap at
// MaxInterval — the schedule a stalled order delivery follows.
func TestBackoffDoublesUpToCap(t *testing.T) {
	if got := Backoff(1); got != InitialInterval {
		t.Errorf("首次退避应为 %s，实际 %s", InitialInterval, got)
	}
	prev := Backoff(1)
	for i := 2; i <= 20; i++ {
		cur := Backoff(i)
		if cur > MaxInterval {
			t.Fatalf("退避不应超过上限 %s，实际 %s", MaxInterval, cur)
		}
		if prev < MaxInterval && cur < prev {
			t.Fatalf("退避应递增或持平，第 %d 次从 %s 变为 %s", i, prev, cur)
		}
		prev = cur
	}
	if prev != MaxInterval {
		t.Errorf("多次退避后应收敛到上限 %s，实际 %s", MaxInterval, prev)
	}
}

// stubSender fails the first call then succeeds.
type stubSender struct {
	calls int
	fail  int
}

func (s *stubSender) SendTelegram(chatID int64, text string) error {
	s.calls++
	if s.calls <= s.fail {
		return errStub
	}
	return nil
}

var errStub = &stubError{}

type stubError struct{}

func (e *stubError) Error() string { return "stub send failure" }

func newTestDB(t *testing.T) *repo.DB {
	t.Helper()
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("设置 TEST_MYSQL_DSN 后运行此集成测试")
	}
	db, err := repo.Open(dsn)
	if err != nil {
		t.Fatalf("连接数据库失败: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// A failed delivery stays pending and is retried; a later success marks it
// sent and fires the kind's hook.
func TestDispatcherRetriesThenDelivers(t *testing.T) {
	db := newTestDB(t)
	sender := &stubSender{fail: 1}
	d := New(db, sender, time.Second, time.Hour)

	kind := "test_kind_" + time.Now().Format("150405.000000000")
	hookFired := 0
	d.RegisterHook(kind, func(model.Notification) { hookFired++ })

	id, err := d.Enqueue(&model.Notification{
		Channel:  model.NotifyTelegramUser,
		TargetID: 123456789,
		Kind:     kind,
		RefType:  "table",
		RefID:    9001,
		Payload:  "hello",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// 第一次投递：失败 -> 仍为 pending，且 attempts=1
	d.processOnce(time.Now())
	if sender.calls != 1 {
		t.Fatalf("应尝试投递 1 次，实际 %d", sender.calls)
	}
	pending, err := db.HasPendingNotification(kind, "table", 9001)
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("首次失败后通知应仍为 pending")
	}

	// 第二次投递：超过退避时间后成功 -> sent + hook
	d.processOnce(time.Now().Add(time.Hour))
	if sender.calls != 2 {
		t.Fatalf("应尝试投递 2 次，实际 %d", sender.calls)
	}
	if pending, _ := db.HasPendingNotification(kind, "table", 9001); pending {
		t.Error("投递成功后不应仍为 pending")
	}
	if hookFired != 1 {
		t.Errorf("投递成功后 hook 应触发 1 次，实际 %d", hookFired)
	}
	_ = id
}
