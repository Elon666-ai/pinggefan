package domain

import (
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
	"orderDishBot/internal/repo"
)

// External API business errors. The website maps these to HTTP status codes.
var (
	ErrExternalNoTable  = errors.New("当前没有开放点餐的团桌")
	ErrExternalClosed   = errors.New("当前不在点餐时间")
	ErrExternalDebt     = errors.New("当前有欠费，无法点餐")
	ErrExternalBadItems = errors.New("点餐内容无效")
)

type ExternalOrderItemInput struct {
	MenuItemID int64
	Seq        int64
	Quantity   int64
}

type ExternalOrderInput struct {
	UserID  int64
	ChatID  int64
	TableID int64
	Items   []ExternalOrderItemInput
}

type ExternalOrderResult struct {
	Table       *model.DiningTable
	Chat        *model.Chat
	Restaurant  *model.Restaurant
	Items       []repo.TableItemDetail
	OrderedAt   time.Time
	TotalQty    int64
	TotalAmount decimal.Decimal
	Balance     decimal.Decimal
	Duplicate   bool
	CanOrder    bool
	Message     string
}

// PlaceExternalOrder implements the external ordering API's idempotent
// semantics: the first call writes the member's order; every later call returns
// their existing order and never changes or re-creates it.
func (s *Service) PlaceExternalOrder(in ExternalOrderInput) (*ExternalOrderResult, error) {
	if in.UserID == 0 {
		return nil, fmt.Errorf("%w: 缺少用户", ErrExternalBadItems)
	}
	t, err := s.resolveExternalTable(in)
	if err != nil {
		return nil, err
	}
	chat, err := s.DB.GetChatByID(t.ChatID)
	if err != nil {
		return nil, fmt.Errorf("%w: 团不存在", ErrExternalNoTable)
	}
	restaurant, err := s.DB.GetRestaurant(t.RestaurantID)
	if err != nil {
		return nil, fmt.Errorf("%w: 餐馆不存在", ErrExternalNoTable)
	}
	if hasDaily, derr := s.DB.HasDailyMenuOptions(restaurant.ID); derr == nil && hasDaily {
		return nil, fmt.Errorf("%w: 该餐馆仅支持网站按每日菜品点餐", ErrExternalBadItems)
	}
	wallet, err := s.DB.GetOrCreateWallet(t.LeaderUserID, in.UserID)
	if err != nil {
		return nil, fmt.Errorf("余额校验失败: %w", err)
	}

	existing, err := s.DB.GetUserTableOrder(t.ID, in.UserID)
	if err != nil {
		return nil, err
	}
	res := &ExternalOrderResult{
		Table: t, Chat: chat, Restaurant: restaurant,
		Items: existing.Items, OrderedAt: existing.OrderedAt,
		TotalQty: existing.TotalQty, TotalAmount: existing.TotalAmount,
		Balance: wallet.Balance,
	}
	if existing.TotalQty > 0 {
		s.ensureChatMember(chat.LeaderUserID, chat.ID, in.UserID)
		res.Duplicate = true
		res.CanOrder = false
		res.Message = externalOrderClosedMessage(t.Status)
		return res, nil
	}

	if t.Status != model.TableOpen {
		return nil, fmt.Errorf("%w：%s", ErrExternalClosed, externalOrderClosedMessage(t.Status))
	}
	if wallet.Balance.IsNegative() {
		return nil, fmt.Errorf("%w（余额 %s）", ErrExternalDebt, wallet.Balance.StringFixed(2))
	}

	lines, err := s.externalOrderLines(restaurant.ID, in.Items)
	if err != nil {
		return nil, err
	}
	placed, err := s.DB.PlaceUserTableOrderOnce(t.ID, in.UserID, lines)
	if err != nil {
		return nil, err
	}
	if !placed {
		// The table closed or another request won the race. Return the order that
		// actually exists rather than pretending this request wrote anything.
		fresh, ferr := s.DB.GetDiningTable(t.ID)
		if ferr == nil {
			t = fresh
		}
		again, gerr := s.DB.GetUserTableOrder(t.ID, in.UserID)
		if gerr != nil {
			return nil, gerr
		}
		res.Table = t
		res.Items = again.Items
		res.OrderedAt = again.OrderedAt
		res.TotalQty = again.TotalQty
		res.TotalAmount = again.TotalAmount
		if again.TotalQty > 0 {
			s.ensureChatMember(chat.LeaderUserID, chat.ID, in.UserID)
			res.Duplicate = true
			res.CanOrder = false
			res.Message = externalOrderClosedMessage(t.Status)
			return res, nil
		}
		return nil, fmt.Errorf("%w：%s", ErrExternalClosed, externalOrderClosedMessage(t.Status))
	}

	final, err := s.DB.GetUserTableOrder(t.ID, in.UserID)
	if err != nil {
		return nil, err
	}
	s.ensureChatMember(chat.LeaderUserID, chat.ID, in.UserID)
	res.Items = final.Items
	res.OrderedAt = final.OrderedAt
	res.TotalQty = final.TotalQty
	res.TotalAmount = final.TotalAmount
	res.CanOrder = true
	res.Message = "点餐成功"
	return res, nil
}

func (s *Service) resolveExternalTable(in ExternalOrderInput) (*model.DiningTable, error) {
	if in.TableID != 0 {
		t, err := s.DB.GetDiningTable(in.TableID)
		if err != nil {
			return nil, fmt.Errorf("%w: 餐桌不存在", ErrExternalNoTable)
		}
		if in.ChatID != 0 && in.ChatID != t.ChatID {
			return nil, fmt.Errorf("%w: 餐桌不属于该团", ErrExternalBadItems)
		}
		return t, nil
	}
	if in.ChatID == 0 {
		return nil, fmt.Errorf("%w: 缺少 chat_id 或 table_id", ErrExternalBadItems)
	}
	if t, err := s.DB.GetOpenTableByChat(in.ChatID); err == nil && t != nil {
		return t, nil
	}
	// 非点餐时间用最近一桌返回已点餐信息；没有历史桌时才报无开放餐桌。
	if t, err := s.DB.GetLatestTableByChat(in.ChatID); err == nil && t != nil {
		return t, nil
	}
	return nil, ErrExternalNoTable
}

func (s *Service) externalOrderLines(restaurantID int64, items []ExternalOrderItemInput) ([]repo.OrderLineInput, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: 至少点一道菜", ErrExternalBadItems)
	}
	seen := map[int64]bool{}
	lines := make([]repo.OrderLineInput, 0, len(items))
	for _, in := range items {
		if in.Quantity <= 0 {
			return nil, fmt.Errorf("%w: 份数必须大于 0", ErrExternalBadItems)
		}
		var item *model.MenuItem
		var err error
		if in.MenuItemID != 0 {
			item, err = s.DB.GetMenuItem(in.MenuItemID)
		} else if in.Seq != 0 {
			item, err = s.DB.GetMenuItemBySeq(restaurantID, in.Seq)
		} else {
			return nil, fmt.Errorf("%w: 需要 menu_item_id 或 seq", ErrExternalBadItems)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: 菜品不存在", ErrExternalBadItems)
		}
		if item.RestaurantID != restaurantID {
			return nil, fmt.Errorf("%w: 菜品不属于本桌餐馆", ErrExternalBadItems)
		}
		if !item.IsActive {
			return nil, fmt.Errorf("%w: 菜品「%s」已下架", ErrExternalBadItems, item.Name)
		}
		if seen[item.ID] {
			return nil, fmt.Errorf("%w: 同一天不能重复点同一道菜", ErrExternalBadItems)
		}
		seen[item.ID] = true
		lines = append(lines, repo.OrderLineInput{MenuItemID: item.ID, Quantity: in.Quantity})
	}
	return lines, nil
}

func externalOrderClosedMessage(status model.TableStatus) string {
	switch status {
	case model.TableOpen:
		return "已点餐，不能取消或重新点餐"
	case model.TableSucceeded:
		return "已截单，进入派餐流程，订单不可取消或更改"
	case model.TableOrderSent, model.TableSupplement, model.TableServing:
		return "已进入派餐时段，订单不可取消或更改"
	case model.TableOrganizerPaid:
		return "团主已代付，订单不可更改"
	case model.TableSettled:
		return "餐桌已结算，订单不可更改"
	case model.TableCancelled:
		return "餐桌已取消，不可更改"
	case model.TableFailed:
		return "拼团失败，不可更改"
	default:
		return "当前不可点餐或更改"
	}
}
