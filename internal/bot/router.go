package bot

import (
	tele "gopkg.in/telebot.v3"
)

func (b *Bot) registerHandlers() {
	b.TB.Handle("/start", b.handleStart)
	b.TB.Handle("/help", b.handleHelp)

	// platform admin
	b.TB.Handle("/newrestaurant", b.handleNewRestaurant)
	b.TB.Handle("/claimlink", b.handleClaimLink)
	b.TB.Handle("/restaurants", b.handleRestaurants)
	b.TB.Handle("/setcontact", b.handleSetContact)
	b.TB.Handle("/disablerestaurant", b.handleDisableRestaurant)
	b.TB.Handle("/unclaim", b.handleUnclaimRestaurant)
	b.TB.Handle("/setchatleader", b.handleSetChatLeader)
	b.TB.Handle("/unsetchatleader", b.handleUnsetChatLeader)
	b.TB.Handle("/chatleader", b.handleChatLeader)
	b.TB.Handle("/storelink", b.handleStoreLink)
	b.TB.Handle("/revokestorelink", b.handleRevokeStoreLink)
	b.TB.Handle("/panel", b.handleAdminPanel)
	b.TB.Handle("/leaderpanel", b.handleLeaderPanel)
	b.TB.Handle("/refund", b.handleRefund)

	// shop owner
	b.TB.Handle("/addmenu", b.handleAddMenu)
	b.TB.Handle("/done", b.handleDone)
	b.TB.Handle("/mymenu", b.handleMyMenu)
	b.TB.Handle("/menuhelp", b.handleMenuHelp)
	b.TB.Handle("/setprice", b.handleSetPrice)
	b.TB.Handle("/edititem", b.handleEditItem)
	b.TB.Handle("/removeitem", b.handleRemoveItem)
	b.TB.Handle("/restoreitem", b.handleRestoreItem)
	b.TB.Handle("/removed", b.handleRemovedItems)
	b.TB.Handle("/orders", b.handleOrders)

	// leader
	b.TB.Handle("/becomeleader", b.handleBecomeLeader)
	b.TB.Handle("/mytemplate", b.handleMyTemplate)
	b.TB.Handle("/opentable", b.handleOpenTable)
	b.TB.Handle("/pick", b.handlePick)
	b.TB.Handle("/closetable", b.handleCloseTable)
	b.TB.Handle("/canceltable", b.handleCancelTable)
	b.TB.Handle("/reopen", b.handleReopen)
	b.TB.Handle("/duplicate", b.handleDuplicateTable)
	b.TB.Handle("/extend", b.handleExtendDeadline)
	b.TB.Handle("/resend", b.handleResend)
	b.TB.Handle("/paid", b.handlePaid)
	b.TB.Handle("/status", b.handleStatus)
	b.TB.Handle("/tablebill", b.handleTableBill)
	b.TB.Handle("/ledtables", b.handleLedTables)
	b.TB.Handle("/setaccount", b.handleSetAccount)
	b.TB.Handle("/myaccounts", b.handleMyAccounts)
	b.TB.Handle("/delaccount", b.handleDelAccount)
	b.TB.Handle("/topups", b.handleTopups)
	b.TB.Handle("/confirmtopup", b.handleConfirmTopup)
	b.TB.Handle("/rejecttopup", b.handleRejectTopup)
	b.TB.Handle("/ledger", b.handleLedger)

	// member
	b.TB.Handle("/menu", b.handleMenu)
	b.TB.Handle("/order", b.handleOrder)
	b.TB.Handle("/dailyset", b.handleDailyCommand)
	b.TB.Handle("/combo", b.handleCombo)
	b.TB.Handle("/today", b.handleTodayCombo)
	b.TB.Handle("/orderbox", b.handleOrderBox)
	b.TB.Handle("/synccombo", b.handleSyncCombo)
	b.TB.Handle("/mytable", b.handleMyTable)
	b.TB.Handle("/cancel", b.handleCancelDish)
	b.TB.Handle("/reorder", b.handleReorder)
	b.TB.Handle("/topup", b.handleTopup)
	b.TB.Handle("/mybalance", b.handleMyBalance)
	b.TB.Handle("/payto", b.handlePayTo)
	b.TB.Handle("/mybills", b.handleMyBills)
	b.TB.Handle("/mytx", b.handleMyTx)

	b.registerButtons()

	// fallbacks: wizard steps, order lines, top-up screenshots
	b.TB.Handle(tele.OnText, b.handleFreeText)
	b.TB.Handle(tele.OnPhoto, b.handlePhoto)
}
