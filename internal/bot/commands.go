package bot

import (
	tele "gopkg.in/telebot.v3"

	"orderDishBot/internal/logx"
)

// registerCommandMenu publishes the "/" command list Telegram shows in its
// input hint. Registered per scope so members aren't shown owner/admin
// commands they can't use, and group chats aren't cluttered with wallet
// commands that only work in private.
func (b *Bot) registerCommandMenu() {
	// 群内：点餐与查看进度
	groupCmds := []tele.Command{
		{Text: "menu", Description: "查看菜单"},
		{Text: "status", Description: "点餐进度，可加桌号查指定桌，如 /status 8"},
		{Text: "mytable", Description: "我点了什么"},
		{Text: "cancel", Description: "取消某道菜，如 /cancel 1"},
		{Text: "combo", Description: "查看本周盒饭"},
		{Text: "extend", Description: "团主：修改开桌截止时间"},
		{Text: "reopen", Description: "团主：重开流团/未代付的桌，如 /reopen 13:00"},
		{Text: "help", Description: "常用命令"},
	}
	if err := b.TB.SetCommands(groupCmds, tele.CommandScope{Type: tele.CommandScopeAllGroupChats}); err != nil {
		logx.Warn("注册群内命令菜单失败", "err", err.Error())
	}

	// 私聊：钱包与个人查询
	privateCmds := []tele.Command{
		{Text: "start", Description: "打开按钮面板"},
		{Text: "mybalance", Description: "我的余额"},
		{Text: "mybills", Description: "我的账单"},
		{Text: "mytx", Description: "我的流水"},
		{Text: "payto", Description: "团主收款账号"},
		{Text: "topup", Description: "充值，如 /topup gcash 500"},
		{Text: "becomeleader", Description: "成为团主"},
		{Text: "help", Description: "常用命令"},
	}
	if err := b.TB.SetCommands(privateCmds, tele.CommandScope{Type: tele.CommandScopeAllPrivateChats}); err != nil {
		logx.Warn("注册私聊命令菜单失败", "err", err.Error())
	}

	logx.Info("命令菜单已注册", "group", len(groupCmds), "private", len(privateCmds))
}
