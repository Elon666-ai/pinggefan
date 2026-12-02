// Package notify implements the durable notification outbox: every outbound
// message is persisted and retried with exponential backoff until delivered,
// so a transient Telegram outage never silently drops an order (see
// doc/web-platform-design.md §9).
package notify

import (
	"fmt"
	"sync"
	"time"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

const (
	// InitialInterval is the first retry delay after a failed delivery.
	InitialInterval = 5 * time.Second
	// MaxInterval caps the exponential backoff.
	MaxInterval  = 5 * time.Minute
	defaultBatch = 50
)

// Sender performs the actual transport. The bot package supplies an
// implementation backed by telebot; tests can supply a stub.
type Sender interface {
	SendTelegram(chatID int64, text string) error
}

// Hook runs after a notification of a given kind is delivered successfully.
// It carries the business side effects (e.g. marking a table order_sent).
type Hook func(n model.Notification)

// Dispatcher drains the notifications table.
type Dispatcher struct {
	db       *repo.DB
	sender   Sender
	interval time.Duration
	maxAge   time.Duration
	batch    int

	mu    sync.RWMutex
	hooks map[string]Hook
}

// New builds a dispatcher. interval/maxAge fall back to sane defaults when <= 0.
func New(db *repo.DB, sender Sender, interval, maxAge time.Duration) *Dispatcher {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	if maxAge <= 0 {
		maxAge = 168 * time.Hour
	}
	return &Dispatcher{
		db:       db,
		sender:   sender,
		interval: interval,
		maxAge:   maxAge,
		batch:    defaultBatch,
		hooks:    map[string]Hook{},
	}
}

// RegisterHook wires a post-delivery side effect for a notification kind.
func (d *Dispatcher) RegisterHook(kind string, h Hook) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hooks[kind] = h
}

// Enqueue persists a notification for asynchronous delivery.
func (d *Dispatcher) Enqueue(n *model.Notification) (int64, error) {
	return d.db.Enqueue(n)
}

// Run drains the outbox until stop is closed.
func (d *Dispatcher) Run(stop <-chan struct{}) {
	logx.Info("通知投递任务已启动", "interval", d.interval.String(), "max_age", d.maxAge.String())
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			logx.Info("通知投递任务已停止")
			return
		case <-ticker.C:
			d.processOnce(time.Now())
		}
	}
}

// processOnce delivers one batch of due notifications. Exported via tests only
// through the internal helper.
func (d *Dispatcher) processOnce(now time.Time) {
	items, err := d.db.ClaimDue(now, d.batch)
	if err != nil {
		logx.Error("outbox 读取待投递失败", "err", err.Error())
		return
	}
	for _, n := range items {
		d.deliver(n)
	}
}

func (d *Dispatcher) deliver(n model.Notification) {
	err := d.send(n)
	if err == nil {
		if e := d.db.MarkNotificationSent(n.ID); e != nil {
			logx.Warn("outbox 标记已发送失败", "id", n.ID, "err", e.Error())
		}
		logx.Info("outbox 投递成功", "id", n.ID, "kind", n.Kind, "channel", string(n.Channel), "attempts", n.Attempts+1)
		d.runHook(n)
		return
	}
	if time.Since(n.CreatedAt) > d.maxAge {
		// Too old to be useful; stop retrying and surface it.
		if e := d.db.MarkNotificationDead(n.ID, err.Error()); e == nil {
			logx.Error("outbox 通知超过存活期，标记为 dead",
				"id", n.ID, "kind", n.Kind, "attempts", n.Attempts+1, "err", err.Error())
		}
		return
	}
	attempts := n.Attempts + 1
	wait := Backoff(attempts)
	if e := d.db.MarkNotificationRetry(n.ID, attempts, time.Now().Add(wait), err.Error()); e != nil {
		logx.Error("outbox 记录重试失败", "id", n.ID, "err", e.Error())
		return
	}
	logx.Warn("outbox 投递失败，稍后重试",
		"id", n.ID, "kind", n.Kind, "attempts", attempts, "next_in", wait.String(), "err", err.Error())
}

func (d *Dispatcher) send(n model.Notification) error {
	switch n.Channel {
	case model.NotifyTelegramUser, model.NotifyTelegramChat:
		if d.sender == nil {
			return fmt.Errorf("未配置发送通道")
		}
		return d.sender.SendTelegram(n.TargetID, n.Payload)
	case model.NotifyInApp:
		return nil // 站内通知落库即视为已送达
	default:
		return fmt.Errorf("未知通知通道 %q", n.Channel)
	}
}

func (d *Dispatcher) runHook(n model.Notification) {
	d.mu.RLock()
	h := d.hooks[n.Kind]
	d.mu.RUnlock()
	if h == nil {
		return
	}
	h(n)
}

// Backoff returns the delay before the given attempt (1-based): 5s, 10s, 20s …
// capped at MaxInterval.
func Backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 20 {
		return MaxInterval
	}
	d := InitialInterval
	for i := 1; i < attempts; i++ {
		d *= 2
		if d >= MaxInterval {
			return MaxInterval
		}
	}
	return d
}
