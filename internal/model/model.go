package model

import (
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type Role string

const (
	RolePlatformAdmin Role = "platform_admin"
	RoleShopOwner     Role = "shop_owner"
	RoleLeader        Role = "leader"
)

type RestaurantStatus string

const (
	RestaurantUnclaimed RestaurantStatus = "unclaimed"
	RestaurantClaimed   RestaurantStatus = "claimed"
	RestaurantDisabled  RestaurantStatus = "disabled"
)

type TableStatus string

const (
	TableOpen          TableStatus = "open"
	TableSucceeded     TableStatus = "succeeded"
	TableFailed        TableStatus = "failed"
	TableOrderSent     TableStatus = "order_sent" // 已下单：订单刚发给店主
	TableSupplement    TableStatus = "supplement" // 补餐时间：可加点，截止前
	TableServing       TableStatus = "serving"    // 出餐时间：不可加点，等待结算
	TableOrganizerPaid TableStatus = "organizer_paid"
	TableSettled       TableStatus = "settled"
	TableCancelled     TableStatus = "cancelled"
)

type BillStatus string

const (
	BillUnpaid BillStatus = "unpaid"
	BillPaid   BillStatus = "paid"
	BillWaived BillStatus = "waived"
)

type TopupStatus string

const (
	TopupPending   TopupStatus = "pending"
	TopupConfirmed TopupStatus = "confirmed"
	TopupRejected  TopupStatus = "rejected"
)

type PayMethod string

const (
	PayGcash PayMethod = "gcash"
	PayCash  PayMethod = "cash"
	// PayUSDT 已停用，仅保留以正确读取历史记录，不再作为可选方式提供。
	PayUSDT PayMethod = "usdt"
)

// ActivePayMethods lists the methods currently offered to users.
func ActivePayMethods() []PayMethod { return []PayMethod{PayGcash, PayCash} }

// IsActivePayMethod reports whether a method may still be used for new top-ups.
func IsActivePayMethod(m PayMethod) bool {
	return m == PayGcash || m == PayCash
}

type TxType string

const (
	TxTopup   TxType = "topup"
	TxConsume TxType = "consume"
	TxRefund  TxType = "refund"
	TxAdjust  TxType = "adjust"
)

type RefType string

const (
	RefTopupRequest RefType = "topup_request"
	RefTableBill    RefType = "table_bill"
	RefManual       RefType = "manual"
)

type User struct {
	ID             int64
	TelegramUserID int64
	TelegramChatID int64
	DisplayName    string
	Phone          string
	CreatedAt      time.Time
}

type LeaderTemplate struct {
	LeaderUserID    int64
	DeliveryAddress string
	DeliveryTime    string
	ContactName     string
	ContactPhone    string
	ContactTime     string
	UpdatedAt       time.Time
}

// PaymentAccount is a leader's receiving account for one payment method.
// Members need this to know where to send money before topping up.
type PaymentAccount struct {
	ID           int64
	LeaderUserID int64
	Method       PayMethod
	Account      string // Gcash 号码或现金说明；上传收款码时可留空
	AccountName  string
	QRPath       string // Gcash 收款码图片路径
	Note         string
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Display renders the account for a member about to transfer funds.
func (a *PaymentAccount) Display() string {
	var lines []string
	if a.Method == PayCash {
		lines = append(lines, "现金："+orPlaceholder(a.Account, "面交团主"))
	} else {
		if a.QRPath != "" {
			lines = append(lines, "Gcash 收款码：见下方图片")
		}
		if a.Account != "" {
			lines = append(lines, "Gcash 号码："+a.Account)
		}
		if a.AccountName != "" {
			lines = append(lines, "户名："+a.AccountName)
		}
	}
	if a.Note != "" {
		lines = append(lines, "备注："+a.Note)
	}
	return strings.Join(lines, "\n")
}

func orPlaceholder(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

type Restaurant struct {
	ID          int64
	Name        string
	Status      RestaurantStatus
	OwnerUserID int64
	ClaimToken  string
	Address     string
	Phone       string
	// OrderContact is the Telegram handle (e.g. @zjf688) shown as the
	// restaurant's ordering contact after a group-buy succeeds.
	OrderContact string
	CreatedBy    int64
	CreatedAt    time.Time
}

type MenuItem struct {
	ID           int64
	RestaurantID int64
	Seq          int64
	Name         string
	Price        decimal.Decimal
	Unit         string
	IsActive     bool
	CreatedAt    time.Time
}

type Chat struct {
	ID int64
	// TelegramChatID is zero when the group exists purely on the platform
	// (no Telegram chat bound) — see design §6.1.
	TelegramChatID int64
	Title          string
	// LeaderUserID is the one leader allowed to open tables in this group.
	// Bound on first open; zero means the group has no leader yet.
	LeaderUserID  int64
	LeaderBoundAt *time.Time
	// InviteCode lets a member join the group from the website.
	InviteCode string
	// Status is active/archived.
	Status    string
	CreatedBy int64
	CreatedAt time.Time
}

// ChatMember is an explicit group membership row. Wallets only record who has
// actually ordered; this records who belongs to the group.
type ChatMember struct {
	ID       int64
	ChatID   int64
	UserID   int64
	Role     string // leader / member
	JoinedAt time.Time
}

// JoinRequest is a member's request to join a group (and thus be able to order
// on its tables), pending the leader's approval.
type JoinRequest struct {
	ID        int64
	ChatID    int64
	UserID    int64
	Message   string
	Status    string // pending / approved / rejected
	CreatedAt time.Time
	DecidedAt *time.Time
	DecidedBy int64
}

// WebSession is a server-side login session for the website. The raw token is
// only ever held by the client cookie; the DB stores its SHA-256 hash.
type WebSession struct {
	ID           int64
	UserID       int64
	TokenHash    string
	ActiveChatID int64
	ExpiresAt    time.Time
	LastSeenAt   time.Time
	IP           string
	UserAgent    string
	CreatedAt    time.Time
}

// NotificationChannel is where an outbox notification is delivered.
type NotificationChannel string

const (
	NotifyTelegramChat NotificationChannel = "telegram_chat"
	NotifyTelegramUser NotificationChannel = "telegram_user"
	NotifyInApp        NotificationChannel = "inapp"
)

// NotificationStatus tracks an outbox row through its lifecycle.
type NotificationStatus string

const (
	NotifyPending NotificationStatus = "pending"
	NotifySent    NotificationStatus = "sent"
	NotifyDead    NotificationStatus = "dead"
)

// Notification is one durable outbox entry. Every outbound message (Telegram
// group / private / in-app) is persisted here and retried until delivered, so
// a transient outage never silently drops an order (see design §9).
type Notification struct {
	ID            int64
	Channel       NotificationChannel
	TargetID      int64
	Kind          string
	RefType       string
	RefID         int64
	Payload       string
	Status        NotificationStatus
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	CreatedAt     time.Time
	SentAt        *time.Time
	ReadAt        *time.Time // channel=inapp 时，站内通知的已读时间
}

type DiningTable struct {
	ID           int64
	Name         string
	ChatID       int64
	LeaderUserID int64
	RestaurantID int64
	MinQuantity  int64
	Deadline     time.Time
	// ServeDate is the calendar day this round's lunch belongs to. Advance
	// orders match on it; it is independent from Deadline (a round may close
	// the evening before the lunch).
	ServeDate *time.Time
	// MealType is lunch/dinner for restaurants with a rotating daily menu.
	MealType        string
	DeliveryAddress string
	DeliveryTime    string
	ContactName     string
	ContactPhone    string
	ContactTime     string
	Status          TableStatus
	TotalQuantity   int64
	OpenedAt        time.Time
	ClosedAt        *time.Time
	OrderSentAt     *time.Time
	OrganizerPaidAt *time.Time
	SettledAt       *time.Time
	CancelledAt     *time.Time
	// SupplementCutoffMinutes is the time-of-day (minutes since midnight) at
	// which the post-order supplement window closes, configured when the table
	// is opened. 540 = 09:00.
	SupplementCutoffMinutes int
	// SupplementDeadline is set once the order is sent to the shop: members may
	// keep placing supplemental orders (boxed meals excluded) until this time,
	// after which the round moves to 出餐时间 and is closed to ordering.
	SupplementDeadline *time.Time
}

// AcceptingSupplements reports whether this table is within its post-order
// supplement window. Supplement ordering is disabled product-wide: once the
// order is sent to the shop it prepares exactly what was ordered, so members
// can no longer add dishes after 已下单. The method is kept (always false) so
// callers stay uniform.
func (t *DiningTable) AcceptingSupplements(now time.Time) bool {
	return false
}

type TableItem struct {
	ID         int64
	TableID    int64
	UserID     int64
	MenuItemID int64
	Quantity   int64
	Note       string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type Wallet struct {
	ID           int64
	LeaderUserID int64
	MemberUserID int64
	Balance      decimal.Decimal
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type WalletTransaction struct {
	ID             int64
	WalletID       int64
	Type           TxType
	Amount         decimal.Decimal
	BalanceBefore  decimal.Decimal
	BalanceAfter   decimal.Decimal
	RefType        RefType
	RefID          *int64
	OperatorUserID int64
	Note           string
	CreatedAt      time.Time
}

type TableBill struct {
	ID            int64
	TableID       int64
	UserID        int64
	Amount        decimal.Decimal
	Status        BillStatus
	PaidAt        *time.Time
	TransactionID *int64
	CreatedAt     time.Time
}

type TopupRequest struct {
	ID           int64
	WalletID     int64
	Method       PayMethod
	Amount       decimal.Decimal
	PhotoFileID  string // Telegram 凭证
	ProofPath    string // 网页上传的凭证图片
	Source       string // telegram / web
	Note         string
	SubmittedBy  int64
	SubmittedAt  time.Time
	Status       TopupStatus
	ConfirmedBy  *int64
	ConfirmedAt  *time.Time
	RejectReason string
	// OCR fields are best-effort extraction from the transfer screenshot. They
	// never auto-confirm a top-up; the leader still reviews and confirms.
	OCRText      string
	OCRAmount    *decimal.Decimal
	OCRReference string
	OCRAt        *time.Time
}

// TokenScope decides which console a link opens. Shop owners and leaders get
// separate consoles with different data, so a link is never valid for both.
type TokenScope string

const (
	ScopeStore  TokenScope = "store"  // 店主：维护菜单
	ScopeLeader TokenScope = "leader" // 团主：收款方式、点餐与应收记录
)

// StoreAccessToken is a time-limited link granting access to one console
// without a Telegram account. The token itself is the credential.
type StoreAccessToken struct {
	ID           int64
	Scope        TokenScope
	RestaurantID int64 // scope=store
	LeaderUserID int64 // scope=leader
	Token        string
	CreatedBy    int64
	CreatedAt    time.Time
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	LastUsedAt   *time.Time
	UseCount     int
}

// Usable reports whether the token still grants access.
func (t *StoreAccessToken) Usable(now time.Time) (bool, string) {
	if t.RevokedAt != nil {
		return false, "该链接已被撤销，请向管理员索取新链接"
	}
	if now.After(t.ExpiresAt) {
		return false, "该链接已过期，请向管理员索取新链接"
	}
	return true, ""
}

// ComboMenu is a weekly boxed-meal offering: one fixed combination per
// weekday, sold as a whole rather than as individually chosen dishes.
type ComboMenu struct {
	ID           int64
	RestaurantID int64
	Name         string
	WeekStart    time.Time
	Price        decimal.Decimal
	Unit         string
	Note         string
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Days         []ComboDay
}

type ComboDay struct {
	ID          int64
	ComboMenuID int64
	Weekday     int
	ServeDate   time.Time
	Dishes      string
	IsActive    bool
	CreatedAt   time.Time
}

// WeekdayLabel renders 1..7 as 周一..周日.
func WeekdayLabel(n int) string {
	names := []string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}
	if n < 1 || n > 7 {
		return ""
	}
	return names[n]
}

const (
	MealLunch  = "lunch"
	MealDinner = "dinner"
)

func MealTypeLabel(s string) string {
	if s == MealDinner {
		return "晚餐"
	}
	return "午餐"
}

// DailyMenuOption is one dish code in a restaurant's rotating weekly menu.
type DailyMenuOption struct {
	ID           int64
	RestaurantID int64
	Weekday      int    // 1=周一 ... 7=周日
	Meal         string // lunch / dinner
	Code         string
	Name         string
	Kind         string // meat / veg
}

type MenuAuditLog struct {
	ID           int64
	RestaurantID int64
	MenuItemID   *int64
	Action       string
	Detail       string
	Actor        string
	IP           string
	CreatedAt    time.Time
}

type RestaurantOrder struct {
	ID           int64
	TableID      int64
	RestaurantID int64
	SummaryText  string
	TotalAmount  decimal.Decimal
	SentAt       time.Time
	IsSupplement bool
}

// AdvanceDayStatus tracks one weekday's planned lunch through to the table it
// was placed on.
type AdvanceDayStatus string

const (
	AdvanceDayPending   AdvanceDayStatus = "pending"
	AdvanceDayApplied   AdvanceDayStatus = "applied"
	AdvanceDaySkipped   AdvanceDayStatus = "skipped"
	AdvanceDayFailed    AdvanceDayStatus = "failed"
	AdvanceDayCancelled AdvanceDayStatus = "cancelled"
	AdvanceDayExpired   AdvanceDayStatus = "expired"
)

// AdvanceAuthorization is a member's standing consent for a leader to place
// their advance orders automatically at one restaurant. It is scoped to the
// group so a leader change invalidates the original consent.
type AdvanceAuthorization struct {
	ID           int64
	UserID       int64
	ChatID       int64
	LeaderUserID int64
	RestaurantID int64
	Status       string // active / revoked
	AuthorizedAt time.Time
	RevokedAt    *time.Time
}

// AdvancePlan is one member's weekly plan for one group + restaurant.
type AdvancePlan struct {
	ID           int64
	UserID       int64
	ChatID       int64
	LeaderUserID int64
	RestaurantID int64
	WeekStart    time.Time
	Status       string // active / cancelled
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Days         []AdvanceDay
}

type AdvanceDay struct {
	ID             int64
	PlanID         int64
	ServeDate      time.Time
	Status         AdvanceDayStatus
	AppliedTableID *int64
	AppliedAt      *time.Time
	FailReason     string
	Items          []AdvanceItem
	// TotalAmount/TotalQty are computed when loading.
	TotalAmount decimal.Decimal
	TotalQty    int64
}

type AdvanceItem struct {
	ID           int64
	DayID        int64
	MenuItemID   int64
	MenuItemName string
	Unit         string
	Quantity     int64
	// UnitPrice is the price snapshot at planning time; the bill still uses
	// the live menu price when the table is settled.
	UnitPrice decimal.Decimal
}

// AdvancePlanView bundles a plan with the authorization state the website
// needs to render the auto-order consent.
type AdvancePlanView struct {
	Plan          *AdvancePlan
	Authorization *AdvanceAuthorization
}

// UserAPIToken is a member's long-lived credential for the external ordering
// API. One token per user; rotating replaces it.
type UserAPIToken struct {
	UserID     int64
	Token      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	LastUsedAt *time.Time
}
