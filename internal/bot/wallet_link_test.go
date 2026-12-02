package bot

import (
	"testing"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// 核心 bug 场景：一个群只绑定一个团主，成员理应只要在群里出现过（未必已
// 成功点单）就能确定归属团主。修复前钱包只在首次点单成功时才建立，导致
// 成员在群里活跃但从未点过餐时，/topup、/mybalance 会报"还没有关联任何团
// 主"，即使群里团主早已绑定。
func TestEnsureMemberWalletLinksToChatLeader(t *testing.T) {
	b := newTestBot(t)
	leader, err := b.DB.GetOrCreateUser(uniqID(), "群主")
	if err != nil {
		t.Fatal(err)
	}
	member, err := b.DB.GetOrCreateUser(uniqID(), "成员")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "关联测试群")
	if err != nil {
		t.Fatal(err)
	}
	if bound, err := b.DB.BindChatLeader(chat.ID, leader.ID); err != nil || !bound {
		t.Fatalf("绑定团主失败: bound=%v err=%v", bound, err)
	}

	// 从未下单，仅在群里出现
	b.ensureMemberWallet(chat.TelegramChatID, member.ID)

	wallets, err := b.DB.ListWalletsByMember(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 1 {
		t.Fatalf("应关联到 1 个团主钱包，实际 %d 个", len(wallets))
	}
	if wallets[0].LeaderUserID != leader.ID {
		t.Errorf("应关联到团主 #%d，实际 #%d", leader.ID, wallets[0].LeaderUserID)
	}
	if !wallets[0].Balance.IsZero() {
		t.Errorf("新建钱包余额应为 0，实际 %s", wallets[0].Balance.StringFixed(2))
	}
}

// 群还没有绑定团主时不应报错，也不应凭空建立钱包关联
func TestEnsureMemberWalletNoopsWithoutBoundLeader(t *testing.T) {
	b := newTestBot(t)
	member, err := b.DB.GetOrCreateUser(uniqID(), "成员")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "未绑定团主的群")
	if err != nil {
		t.Fatal(err)
	}

	b.ensureMemberWallet(chat.TelegramChatID, member.ID)

	wallets, err := b.DB.ListWalletsByMember(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 0 {
		t.Errorf("未绑定团主的群不应建立任何钱包关联，实际 %d 个", len(wallets))
	}
}

// 群从未在数据库出现过（telegram_chat_id 查无记录）时同样应静默跳过
func TestEnsureMemberWalletNoopsForUnknownChat(t *testing.T) {
	b := newTestBot(t)
	member, err := b.DB.GetOrCreateUser(uniqID(), "成员")
	if err != nil {
		t.Fatal(err)
	}

	// 从未调用过 GetOrCreateChat，数据库里没有这个群
	b.ensureMemberWallet(-uniqID(), member.ID)

	wallets, err := b.DB.ListWalletsByMember(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 0 {
		t.Errorf("未知群不应建立任何钱包关联，实际 %d 个", len(wallets))
	}
}

// 已经点过餐（钱包已存在）的成员再次触发不应产生重复钱包或清空余额
func TestEnsureMemberWalletIsIdempotent(t *testing.T) {
	b := newTestBot(t)
	leader, err := b.DB.GetOrCreateUser(uniqID(), "群主")
	if err != nil {
		t.Fatal(err)
	}
	member, err := b.DB.GetOrCreateUser(uniqID(), "成员")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "幂等测试群")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.DB.BindChatLeader(chat.ID, leader.ID); err != nil {
		t.Fatal(err)
	}

	wallet, err := b.DB.GetOrCreateWallet(leader.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.DB.ApplyWalletChange(wallet.ID, model.TxTopup, decimal.NewFromInt(50),
		model.RefManual, nil, leader.ID, "预先充值"); err != nil {
		t.Fatal(err)
	}

	b.ensureMemberWallet(chat.TelegramChatID, member.ID)

	wallets, err := b.DB.ListWalletsByMember(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 1 {
		t.Fatalf("不应产生重复钱包，实际 %d 个", len(wallets))
	}
	if got := wallets[0].Balance.StringFixed(2); got != "50.00" {
		t.Errorf("已有余额不应被重置，实际 %s", got)
	}
}

// 核心 bug 场景（生产反馈）：成员从未在群里发过消息，只私聊过 bot 就直接
// /topup。ensureMemberWallet 挂在 currentUser 的群内分支，永远轮不到她。
// reconcileWalletFromGroups 是补救路径，但 newTestBot 不带 *tele.Bot（没有
// 真实 Bot API 可用），所以只能验证它在 b.TB == nil 时静默跳过、不 panic、
// 不产生任何钱包——真正命中 Telegram API 的分支需要真实 bot 环境覆盖。
func TestReconcileWalletFromGroupsNoopsWithoutTelegramClient(t *testing.T) {
	b := newTestBot(t)
	member, err := b.DB.GetOrCreateUser(uniqID(), "只私聊过的成员")
	if err != nil {
		t.Fatal(err)
	}
	leader, err := b.DB.GetOrCreateUser(uniqID(), "群主")
	if err != nil {
		t.Fatal(err)
	}
	chat, err := b.DB.GetOrCreateChat(-uniqID(), "补救逻辑测试群")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.DB.BindChatLeader(chat.ID, leader.ID); err != nil {
		t.Fatal(err)
	}

	// b.TB 为 nil：不该 panic，也不该在没有真实 API 校验成员身份的情况下
	// 就凭空建立钱包关联。
	b.reconcileWalletFromGroups(member.ID, member.TelegramUserID)

	wallets, err := b.DB.ListWalletsByMember(member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 0 {
		t.Errorf("没有 Telegram 客户端时不应凭空建立钱包关联，实际 %d 个", len(wallets))
	}
}

// listMemberWallets 已有钱包时应直接返回，不触发补救查询
func TestListMemberWalletsSkipsReconcileWhenWalletExists(t *testing.T) {
	b := newTestBot(t)
	leader, err := b.DB.GetOrCreateUser(uniqID(), "群主")
	if err != nil {
		t.Fatal(err)
	}
	member, err := b.DB.GetOrCreateUser(uniqID(), "成员")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.DB.GetOrCreateWallet(leader.ID, member.ID); err != nil {
		t.Fatal(err)
	}

	wallets, err := b.listMemberWallets(member)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 1 {
		t.Fatalf("应直接返回已有的 1 个钱包，实际 %d 个", len(wallets))
	}
}

// listMemberWallets 无钱包且无 Telegram 客户端可用时应返回空列表而非报错
func TestListMemberWalletsReturnsEmptyWithoutTelegramClient(t *testing.T) {
	b := newTestBot(t)
	member, err := b.DB.GetOrCreateUser(uniqID(), "全新成员")
	if err != nil {
		t.Fatal(err)
	}

	wallets, err := b.listMemberWallets(member)
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 0 {
		t.Errorf("全新成员且无补救来源时应为空，实际 %d 个", len(wallets))
	}
}
