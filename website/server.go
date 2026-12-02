// Package website serves the standalone ordering platform: a Vue3 SPA backed
// by the same domain.Service the Telegram bot uses. See
// doc/web-platform-design.md.
package website

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"time"

	"orderDishBot/internal/config"
	"orderDishBot/internal/domain"
	"orderDishBot/internal/logx"
	"orderDishBot/internal/repo"
)

//go:embed all:assets
var assetsFS embed.FS

// Server hosts the website API and SPA.
type Server struct {
	db  *repo.DB
	svc *domain.Service
	cfg *config.Config

	// botUsername renders the Telegram Login Widget for browser visitors.
	botUsername string

	// notifier sends (and pins) group announcements — e.g. the open-table
	// notice — via the bot. Optional: the site stays usable without Telegram.
	notifier Notifier

	assets fs.FS
}

// Notifier sends a group message and pins it. Implemented by the bot.
type Notifier interface {
	// NotifyChatPinned sends text to a Telegram group and pins it, returning
	// the pinned message id (0 when it could not be sent).
	NotifyChatPinned(telegramChatID int64, text string) int64
}

// SetNotifier wires Telegram announcements into the website.
func (s *Server) SetNotifier(n Notifier) { s.notifier = n }

// NewServer wires the website to the database and configuration.
func NewServer(db *repo.DB, cfg *config.Config, botUsername string) (*Server, error) {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		return nil, err
	}
	return &Server{
		db:          db,
		svc:         domain.NewService(db),
		cfg:         cfg,
		botUsername: botUsername,
		assets:      sub,
	}, nil
}

// Routes builds the handler tree. The platform owns the root path; the admin
// console is composed in front of it under its own prefix (see cmd/server).
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/auth/webapp", s.handleAuthWebApp)
	mux.HandleFunc("GET /api/auth/telegram", s.handleAuthTelegram)
	mux.HandleFunc("POST /api/auth/telegram", s.handleAuthTelegram)
	mux.HandleFunc("POST /api/auth/dev", s.handleAuthDev)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("GET /api/meta", s.handleMeta)

	// 账号：API Token 查看 / 生成或更新 / 删除
	mux.HandleFunc("GET /api/me/api-token", s.handleMyAPITokenGet)
	mux.HandleFunc("POST /api/me/api-token", s.handleMyAPITokenCreate)
	mux.HandleFunc("DELETE /api/me/api-token", s.handleMyAPITokenDelete)

	// 外部系统点餐 API（Authorization: Bearer <token>）
	mux.HandleFunc("GET /api/v1/tables", s.handleExternalTables)
	mux.HandleFunc("GET /api/v1/tables/{id}", s.handleExternalTableDetail)
	mux.HandleFunc("POST /api/v1/orders", s.handleExternalOrder)

	// 团与成员
	mux.HandleFunc("GET /api/groups", s.handleGroups)
	mux.HandleFunc("POST /api/groups", s.handleCreateGroup)
	mux.HandleFunc("GET /api/groups/{id}", s.handleGroupDetail)
	mux.HandleFunc("PATCH /api/groups/{id}", s.handleRenameGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)
	mux.HandleFunc("GET /api/groups/{id}/tables", s.handleGroupTables)
	mux.HandleFunc("GET /api/telegram-groups", s.handleTelegramGroups)
	mux.HandleFunc("GET /api/restaurants", s.handleRestaurantList)
	mux.HandleFunc("GET /api/restaurants/{id}", s.handleRestaurantDetail)

	// 店家后台：菜单与餐桌
	mux.HandleFunc("GET /api/owner/restaurants", s.handleOwnerRestaurants)
	mux.HandleFunc("POST /api/owner/contact", s.handleOwnerSaveContact)
	mux.HandleFunc("GET /api/owner/menu", s.handleOwnerMenu)
	mux.HandleFunc("POST /api/owner/menu", s.handleOwnerAddItem)
	mux.HandleFunc("POST /api/owner/menu/{id}", s.handleOwnerUpdateItem)
	mux.HandleFunc("DELETE /api/owner/menu/{id}", s.handleOwnerDeactivateItem)
	mux.HandleFunc("POST /api/owner/menu/{id}/restore", s.handleOwnerRestoreItem)
	mux.HandleFunc("GET /api/owner/tables", s.handleOwnerTables)
	mux.HandleFunc("GET /api/owner/tables/{id}", s.handleOwnerTableDetail)

	// 提前点餐（仅网站）
	mux.HandleFunc("GET /api/advance", s.handleAdvanceGet)
	mux.HandleFunc("PUT /api/advance", s.handleAdvanceSave)
	mux.HandleFunc("DELETE /api/advance/{id}", s.handleAdvanceCancel)
	mux.HandleFunc("POST /api/advance/days/{id}/retry", s.handleAdvanceRetry)
	mux.HandleFunc("DELETE /api/advance/authorizations/{id}", s.handleAdvanceRevoke)

	// 餐桌与点餐
	mux.HandleFunc("POST /api/tables", s.handleOpenTable)
	mux.HandleFunc("GET /api/tables/{id}", s.handleTableDetail)
	mux.HandleFunc("POST /api/tables/{id}/items", s.handlePlaceOrder)
	mux.HandleFunc("DELETE /api/tables/{id}/items/{itemId}", s.handleCancelItem)
	mux.HandleFunc("POST /api/tables/{id}/reorder", s.handleReorder)
	mux.HandleFunc("POST /api/tables/{id}/close", s.handleCloseTable)
	mux.HandleFunc("POST /api/tables/{id}/resend", s.handleResendOrder)
	mux.HandleFunc("POST /api/tables/{id}/cancel", s.handleCancelTable)
	mux.HandleFunc("POST /api/tables/{id}/join", s.handleJoinTable)

	// 钱包：余额 / 账单 / 流水 / 充值
	mux.HandleFunc("GET /api/me/wallets", s.handleMyWallets)
	mux.HandleFunc("GET /api/me/bills", s.handleMyBills)
	mux.HandleFunc("GET /api/me/transactions", s.handleMyTransactions)
	mux.HandleFunc("GET /api/topups", s.handleMyTopups)
	mux.HandleFunc("POST /api/topups", s.handleSubmitTopup)
	mux.HandleFunc("GET /api/topups/{id}/proof", s.handleTopupProof)
	mux.HandleFunc("GET /api/leaders/{id}/accounts", s.handleMemberViewLeaderAccounts)
	mux.HandleFunc("GET /api/leaders/{id}/qr/{name}", s.handleLeaderQR)

	// 餐桌团主动作：延期 / 重开 / 结算 / 退款
	mux.HandleFunc("POST /api/tables/{id}/extend", s.handleExtendDeadline)
	mux.HandleFunc("POST /api/tables/{id}/delivery", s.handleUpdateDelivery)
	mux.HandleFunc("POST /api/tables/{id}/reopen", s.handleReopenRound)
	mux.HandleFunc("POST /api/tables/{id}/settle", s.handleSettle)
	mux.HandleFunc("POST /api/tables/{id}/refund", s.handleRefund)

	// 团主后台：充值确认 / 应收 / 台账 / 收款方式
	mux.HandleFunc("GET /api/leader/tables", s.handleLeaderTables)
	mux.HandleFunc("GET /api/leader/template", s.handleLeaderTemplate)
	mux.HandleFunc("GET /api/leader/join-requests", s.handleLeaderJoinRequests)
	mux.HandleFunc("POST /api/leader/join-requests/{id}/approve", s.handleLeaderJoinApprove)
	mux.HandleFunc("POST /api/leader/join-requests/{id}/reject", s.handleLeaderJoinReject)
	mux.HandleFunc("GET /api/leader/topups", s.handleLeaderTopups)
	mux.HandleFunc("POST /api/leader/topups/{id}/confirm", s.handleLeaderConfirmTopup)
	mux.HandleFunc("POST /api/leader/topups/{id}/reject", s.handleLeaderRejectTopup)
	mux.HandleFunc("GET /api/leader/bills", s.handleLeaderBills)
	mux.HandleFunc("GET /api/leader/members", s.handleLeaderMembers)
	mux.HandleFunc("POST /api/leader/red-packet", s.handleLeaderSendRedPacket)
	mux.HandleFunc("GET /api/leader/transactions", s.handleLeaderTransactions)
	mux.HandleFunc("GET /api/leader/accounts", s.handleLeaderAccounts)
	mux.HandleFunc("POST /api/leader/accounts", s.handleLeaderSaveAccount)
	mux.HandleFunc("DELETE /api/leader/accounts/{method}", s.handleLeaderDeleteAccount)

	// P4：站内通知
	mux.HandleFunc("GET /api/notifications", s.handleNotifications)
	mux.HandleFunc("POST /api/notifications/read-all", s.handleNotificationsReadAll)
	mux.HandleFunc("POST /api/notifications/{id}/read", s.handleNotificationRead)

	// P4：实时（SSE）
	mux.HandleFunc("GET /api/tables/{id}/events", s.handleTableEvents)

	// P4：CSV 导出
	mux.HandleFunc("GET /api/leader/export/bills.csv", s.handleExportBills)
	mux.HandleFunc("GET /api/leader/export/transactions.csv", s.handleExportTransactions)
	mux.HandleFunc("GET /api/leader/export/members.csv", s.handleExportMembers)

	// 静态资源与 SPA 外壳不加方法限定，避免与 /api/ 的方法限定模式冲突
	// （net/http ServeMux 不允许"路径更宽但方法更窄"的重叠模式）。
	mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(s.assets))))

	// 未匹配的 /api/* 返回 404，而不是落到 SPA 外壳上
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})

	mux.HandleFunc("/", s.handleIndex)

	return s.accessLog(mux)
}

// handleIndex serves the SPA shell for any non-API, non-asset path so the
// client router can take over.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(s.assets, "index.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

// accessLog records each request with status and duration, matching the admin
// console's logging.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		attrs := []any{
			"method", r.Method, "path", r.URL.Path,
			"status", rec.status, "ip", clientIP(r),
			"cost_ms", time.Since(start).Milliseconds(),
		}
		if rec.status >= 500 {
			logx.Error("网站请求", attrs...)
		} else if rec.status >= 400 {
			logx.Warn("网站请求", attrs...)
		} else {
			logx.Info("网站请求", attrs...)
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Flush forwards to the underlying writer so SSE streaming keeps working
// through the access-log wrapper (which otherwise hides http.Flusher).
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
