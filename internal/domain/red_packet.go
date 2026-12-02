package domain

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/logx"
	"orderDishBot/internal/model"
)

type RedPacketResult struct {
	MemberUserID int64
	MemberName   string
	Amount       decimal.Decimal
	NewBalance   decimal.Decimal
	Note         string
}

// SendRedPacket credits a member's wallet under the leader, used for manual
// partial refunds and goodwill payments. The recipient must already be a
// diner under this leader (wallet exists) or an explicit member of one of the
// leader's groups. Each call is an independent credit.
func (s *Service) SendRedPacket(leaderUserID, memberUserID int64, amount decimal.Decimal, note string) (*RedPacketResult, error) {
	if leaderUserID == 0 || memberUserID == 0 {
		return nil, fmt.Errorf("参数不完整")
	}
	if leaderUserID == memberUserID {
		return nil, fmt.Errorf("不能给自己发红包")
	}
	if !amount.IsPositive() {
		return nil, fmt.Errorf("红包金额必须大于 0")
	}

	_, walletErr := s.DB.GetWallet(leaderUserID, memberUserID)
	if walletErr == sql.ErrNoRows {
		isMember, err := s.DB.IsMemberOfLeaderGroups(leaderUserID, memberUserID)
		if err != nil {
			return nil, fmt.Errorf("校验团员失败: %w", err)
		}
		if !isMember {
			return nil, fmt.Errorf("该用户不是您的团员")
		}
	} else if walletErr != nil {
		return nil, fmt.Errorf("查询钱包失败: %w", walletErr)
	}

	member, err := s.DB.GetUser(memberUserID)
	if err != nil {
		return nil, fmt.Errorf("团员不存在")
	}
	wallet, err := s.DB.GetOrCreateWallet(leaderUserID, memberUserID)
	if err != nil {
		return nil, fmt.Errorf("获取钱包失败: %w", err)
	}

	note = strings.TrimSpace(note)
	ledgerNote := "红包"
	if note != "" {
		ledgerNote = "红包：" + note
	}
	newBalance, txID, err := s.DB.ApplyWalletChange(wallet.ID, model.TxRefund,
		amount, model.RefManual, nil, leaderUserID, ledgerNote)
	if err != nil {
		return nil, fmt.Errorf("发放红包失败: %w", err)
	}

	logx.Info("团主发红包",
		"leader_id", leaderUserID, "member_id", memberUserID,
		"member", member.DisplayName, "amount", amount.StringFixed(2),
		"balance", newBalance.StringFixed(2), "tx_id", txID, "note", note)

	return &RedPacketResult{
		MemberUserID: memberUserID,
		MemberName:   member.DisplayName,
		Amount:       amount,
		NewBalance:   newBalance,
		Note:         note,
	}, nil
}
