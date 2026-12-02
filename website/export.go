package website

import (
	"encoding/csv"
	"net/http"
	"strconv"

	"orderDishBot/internal/domain"
)

// writeCSV writes a UTF-8 BOM (so Excel opens Chinese correctly) followed by
// the rows, as a download.
func writeCSV(w http.ResponseWriter, filename string, header []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+filename+"\"")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	for _, row := range rows {
		_ = cw.Write(row)
	}
	cw.Flush()
}

// handleExportBills exports the leader's receivables as CSV.
func (s *Server) handleExportBills(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	bills, err := s.db.ListBillsByLeader(u.ID, 5000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rows := make([][]string, 0, len(bills))
	for _, b := range bills {
		rows = append(rows, []string{
			strconv.FormatInt(b.ID, 10), b.TableName, b.DisplayName,
			b.Amount.StringFixed(2), domain.BillStatusLabel(b.Status),
			b.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	writeCSV(w, "bills.csv", []string{"账单ID", "餐桌", "成员", "金额", "状态", "时间"}, rows)
}

// handleExportTransactions exports the leader's wallet transactions as CSV.
func (s *Server) handleExportTransactions(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	txs, err := s.db.ListTransactionsByLeader(u.ID, 5000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rows := make([][]string, 0, len(txs))
	for _, t := range txs {
		rows = append(rows, []string{
			strconv.FormatInt(t.ID, 10), t.MemberName, domain.TxTypeLabel(t.Type),
			t.Amount.StringFixed(2), t.BalanceAfter.StringFixed(2), t.Note,
			t.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	writeCSV(w, "transactions.csv",
		[]string{"流水ID", "成员", "类型", "金额", "余额", "备注", "时间"}, rows)
}

// handleExportMembers exports the leader's member balances as CSV.
func (s *Server) handleExportMembers(w http.ResponseWriter, r *http.Request) {
	_, u, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	wallets, err := s.db.ListWalletsByLeader(u.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rows := make([][]string, 0, len(wallets))
	for _, wl := range wallets {
		flag := ""
		if wl.Balance.IsNegative() {
			flag = "欠费"
		}
		rows = append(rows, []string{wl.MemberName, wl.Balance.StringFixed(2), flag})
	}
	writeCSV(w, "members.csv", []string{"成员", "余额", "备注"}, rows)
}
