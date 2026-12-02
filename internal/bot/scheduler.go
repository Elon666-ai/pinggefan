package bot

import (
	"time"

	"orderDishBot/internal/logx"
)

// StartDeadlineScheduler periodically evaluates open tables whose deadline has
// passed, announcing success or failure to the originating group.
func (b *Bot) StartDeadlineScheduler(interval time.Duration, stop <-chan struct{}) {
	logx.Info("截止时间扫描任务已启动", "interval", interval.String())
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				logx.Info("截止时间扫描任务已停止")
				return
			case <-ticker.C:
				b.processExpiredTables()
			}
		}
	}()
}

func (b *Bot) processExpiredTables() {
	tables, err := b.DB.ListExpiredOpenTables(time.Now())
	if err != nil {
		logx.Error("扫描到期餐桌失败", "err", err.Error())
		return
	}
	if len(tables) == 0 {
		return
	}
	logx.Info("发现到期餐桌", "count", len(tables))

	for i := range tables {
		t := tables[i]
		chat, err := b.DB.GetChatByID(t.ChatID)
		if err != nil {
			logx.Error("查找餐桌所属群失败",
				"table_id", t.ID, "chat_id", t.ChatID, "err", err.Error())
			continue
		}
		if err := b.evaluateAndAnnounce(&t, chat.TelegramChatID, false); err != nil {
			logx.Error("自动结算餐桌失败",
				"table_id", t.ID, "table", t.Name, "err", err.Error())
		}
	}
}
