package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"orderDishBot/internal/admin"
	"orderDishBot/internal/bot"
	"orderDishBot/internal/config"
	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/repo"
	"orderDishBot/website"
)

func main() {
	dir := flag.String("dir", ".", "配置目录（含 .env 与 conf/）")
	flag.Parse()

	cfg, err := config.Load(*dir)
	if err != nil {
		// logging isn't configured yet, so fall back to the stdlib logger
		log.Fatalf("加载配置失败: %v", err)
	}

	if err := logx.Init(logx.Config{
		Dir:       cfg.Log.Dir,
		Level:     cfg.Log.Level,
		Console:   cfg.Log.Console,
		MaxSizeMB: cfg.Log.MaxSizeMB,
		MaxFiles:  cfg.Log.MaxFiles,
		JSON:      cfg.Log.JSON,
	}); err != nil {
		log.Fatalf("初始化日志失败: %v", err)
	}
	defer logx.Close()

	logx.Info("服务启动",
		"env", cfg.Env,
		"mysql", cfg.MySQL.Host, "db", cfg.MySQL.DBName,
		"http_addr", cfg.HTTPAddr(),
		"log_dir", cfg.Log.Dir, "log_level", cfg.Log.Level)

	db, err := repo.Open(cfg.DSN())
	if err != nil {
		logx.Error("连接数据库失败", "err", err.Error())
		log.Fatalf("连接数据库失败: %v", err)
	}
	defer db.Close()
	logx.Info("数据库已连接（迁移已执行）")

	// 先按当前时间推进补餐/出餐状态（老数据可能停在 order_sent）。
	if err := db.AdvanceSupplementStatuses(time.Now()); err != nil {
		logx.Error("推进补餐/出餐状态失败", "err", err.Error())
	}
	// 老版本在发单时不生成应收账单，升级后先把已下单的桌子补上，否则团主后台
	// 一直显示应收 0。幂等：已有账单的桌子不动。
	if err := domain.NewService(db).BackfillOrderSentBills(); err != nil {
		logx.Error("回填应收账单失败", "err", err.Error())
	}

	stop := make(chan struct{})
	// 餐桌时间线（已下单 → 补餐时间 → 出餐时间）的推进不依赖 Telegram，
	// 即使 bot 未启用也要按时把补餐窗口关掉。
	go runTableTimeTicker(db, stop)

	// The bot needs to reach Telegram; the web servers do not. Keep them
	// serving even when Telegram is unreachable (bad token, no network), so
	// operators can still inspect data and fix configuration.
	var b *bot.Bot
	botUsername := cfg.Admin.BotUsername
	if !cfg.Telegram.IsEnabled() {
		logx.Warn("Telegram bot 已禁用（TELEGRAM_ENABLED=false），仅启动网页服务")
	} else if b, err = bot.New(cfg, db); err != nil {
		logx.Warn("机器人初始化失败，仅启动网页服务", "err", err.Error())
	} else {
		botUsername = b.TB.Me.Username
		b.StartDeadlineScheduler(time.Minute, stop)
		go b.Start()
		// 持久化通知投递（outbox）：失败的发单会一直重试直到送达
		go b.Notifier.Run(stop)
	}

	adminSrv, err := admin.NewServer(db, cfg, botUsername)
	if err != nil {
		logx.Error("初始化管理后台失败", "err", err.Error())
		log.Fatalf("初始化管理后台失败: %v", err)
	}
	if b != nil {
		// 让后台里的操作（如确认充值）能通知到 Telegram
		adminSrv.SetNotifier(b)
	}

	// 顶层路由：后台挂在不可猜测前缀下，网站占用根路径。
	// http.ServeMux 按最长前缀匹配，两者互不干扰。
	top := http.NewServeMux()
	basePath := normalizeBasePath(adminSrv.BasePath())
	if basePath != "" {
		top.Handle(basePath+"/", adminSrv.Handler())
		top.Handle(basePath, http.RedirectHandler(basePath+"/", http.StatusMovedPermanently))
	} else {
		top.Handle("/", adminSrv.Handler())
	}

	if cfg.WebCanServe() {
		webSrv, werr := website.NewServer(db, cfg, botUsername)
		if werr != nil {
			logx.Error("初始化网站失败", "err", werr.Error())
		} else {
			if b != nil {
				// 让网站的开桌/创建团也能向 TG 群发公告并置顶
				webSrv.SetNotifier(b)
			}
			top.Handle("/", webSrv.Routes())
			logx.Info("团餐网站已启动", "mount", "/")
		}
	} else if cfg.Web.IsEnabled() {
		logx.Warn("网站未启用：需为后台配置 admin.basePath，网站才能占用根路径")
	}

	go func() {
		if err := http.ListenAndServe(cfg.HTTPAddr(), top); err != nil {
			logx.Error("HTTP 服务退出", "err", err.Error())
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	s := <-sig

	logx.Info("收到退出信号，正在关闭", "signal", s.String())
	close(stop)
	if b != nil {
		b.Stop()
	}
	logx.Info("服务已停止")
}

// runTableTimeTicker advances post-order rounds along the
// order_sent -> supplement -> serving timeline once a minute, independently of
// the Telegram bot (which may be disabled).
func runTableTimeTicker(db *repo.DB, stop <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			now := time.Now()
			if err := db.AdvanceSupplementStatuses(now); err != nil {
				logx.Error("推进补餐/出餐状态失败", "err", err.Error())
			}
			// 提前点餐：过了用餐日仍未落单的，标记为已过期。
			if n, err := domain.NewService(db).ExpireAdvanceDays(now); err != nil {
				logx.Error("过期提前点餐失败", "err", err.Error())
			} else if n > 0 {
				logx.Info("提前点餐已过期", "days", n)
			}
		}
	}
}

// normalizeBasePath mirrors the admin console's normalization so the top-level
// mux mounts the console under exactly the prefix it expects.
func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}
