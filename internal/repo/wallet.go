package repo

import (
	"database/sql"
	"fmt"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

func (db *DB) GetOrCreateWallet(leaderUserID, memberUserID int64) (*model.Wallet, error) {
	w, err := db.GetWallet(leaderUserID, memberUserID)
	if err == sql.ErrNoRows {
		if _, err := db.Exec(`INSERT IGNORE INTO wallets(leader_user_id, member_user_id, balance) VALUES(?,?,0)`,
			leaderUserID, memberUserID); err != nil {
			return nil, err
		}
		return db.GetWallet(leaderUserID, memberUserID)
	}
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (db *DB) GetWallet(leaderUserID, memberUserID int64) (*model.Wallet, error) {
	row := db.QueryRow(`SELECT id, leader_user_id, member_user_id, balance, created_at, updated_at
		FROM wallets WHERE leader_user_id = ? AND member_user_id = ?`, leaderUserID, memberUserID)
	return scanWallet(row)
}

func (db *DB) GetWalletByID(id int64) (*model.Wallet, error) {
	row := db.QueryRow(`SELECT id, leader_user_id, member_user_id, balance, created_at, updated_at FROM wallets WHERE id = ?`, id)
	return scanWallet(row)
}

type WalletDetail struct {
	model.Wallet
	MemberName string
	LeaderName string
}

// ListWalletsByLeader powers the leader's /ledger view.
func (db *DB) ListWalletsByLeader(leaderUserID int64) ([]WalletDetail, error) {
	rows, err := db.Query(`SELECT w.id, w.leader_user_id, w.member_user_id, w.balance, w.created_at, w.updated_at,
		m.display_name, l.display_name
		FROM wallets w
		JOIN users m ON m.id = w.member_user_id
		JOIN users l ON l.id = w.leader_user_id
		WHERE w.leader_user_id = ? ORDER BY w.balance ASC`, leaderUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWalletDetails(rows)
}

// ListWalletsByMember powers the member's /mybalance view.
func (db *DB) ListWalletsByMember(memberUserID int64) ([]WalletDetail, error) {
	rows, err := db.Query(`SELECT w.id, w.leader_user_id, w.member_user_id, w.balance, w.created_at, w.updated_at,
		m.display_name, l.display_name
		FROM wallets w
		JOIN users m ON m.id = w.member_user_id
		JOIN users l ON l.id = w.leader_user_id
		WHERE w.member_user_id = ? ORDER BY w.id`, memberUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWalletDetails(rows)
}

func scanWalletDetails(rows *sql.Rows) ([]WalletDetail, error) {
	var out []WalletDetail
	for rows.Next() {
		var d WalletDetail
		var balance string
		var mName, lName sql.NullString
		if err := rows.Scan(&d.ID, &d.LeaderUserID, &d.MemberUserID, &balance, &d.CreatedAt, &d.UpdatedAt, &mName, &lName); err != nil {
			return nil, err
		}
		b, err := decimal.NewFromString(balance)
		if err != nil {
			return nil, err
		}
		d.Balance = b
		d.MemberName = mName.String
		d.LeaderName = lName.String
		out = append(out, d)
	}
	return out, rows.Err()
}

func scanWallet(row *sql.Row) (*model.Wallet, error) {
	var w model.Wallet
	var balance string
	if err := row.Scan(&w.ID, &w.LeaderUserID, &w.MemberUserID, &balance, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return nil, err
	}
	b, err := decimal.NewFromString(balance)
	if err != nil {
		return nil, err
	}
	w.Balance = b
	return &w, nil
}

// ApplyWalletChange atomically adjusts a wallet balance and appends a transaction
// row. Balance is allowed to go negative (overdraft is permitted by design).
// Returns the new balance and the inserted transaction id.
func (db *DB) ApplyWalletChange(walletID int64, txType model.TxType, amount decimal.Decimal,
	refType model.RefType, refID *int64, operatorUserID int64, note string) (decimal.Decimal, int64, error) {

	var newBalance decimal.Decimal
	var txID int64

	err := db.WithTx(func(tx *sql.Tx) error {
		var balanceStr string
		// lock the wallet row for the duration of the transaction
		if err := tx.QueryRow(`SELECT balance FROM wallets WHERE id = ? FOR UPDATE`, walletID).Scan(&balanceStr); err != nil {
			return fmt.Errorf("lock wallet: %w", err)
		}
		before, err := decimal.NewFromString(balanceStr)
		if err != nil {
			return err
		}
		after := before.Add(amount)

		if _, err := tx.Exec(`UPDATE wallets SET balance = ? WHERE id = ?`, after.StringFixed(2), walletID); err != nil {
			return fmt.Errorf("update balance: %w", err)
		}

		res, err := tx.Exec(`INSERT INTO wallet_transactions
			(wallet_id, type, amount, balance_before, balance_after, ref_type, ref_id, operator_user_id, note)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			walletID, string(txType), amount.StringFixed(2), before.StringFixed(2), after.StringFixed(2),
			string(refType), refID, operatorUserID, nullIfEmpty(note))
		if err != nil {
			return fmt.Errorf("insert transaction: %w", err)
		}
		txID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		newBalance = after
		return nil
	})

	return newBalance, txID, err
}

type TransactionDetail struct {
	model.WalletTransaction
	MemberName string
	LeaderName string
}

func (db *DB) ListTransactionsByWallet(walletID int64, limit int) ([]TransactionDetail, error) {
	rows, err := db.Query(`SELECT wt.id, wt.wallet_id, wt.type, wt.amount, wt.balance_before, wt.balance_after,
		wt.ref_type, wt.ref_id, wt.operator_user_id, wt.note, wt.created_at, m.display_name, l.display_name
		FROM wallet_transactions wt
		JOIN wallets w ON w.id = wt.wallet_id
		JOIN users m ON m.id = w.member_user_id
		JOIN users l ON l.id = w.leader_user_id
		WHERE wt.wallet_id = ? ORDER BY wt.id DESC LIMIT ?`, walletID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTransactionDetails(rows)
}

// ListTransactionsByLeader returns every transaction across the leader's
// members' wallets, powering the leader console's ledger view.
func (db *DB) ListTransactionsByLeader(leaderUserID int64, limit int) ([]TransactionDetail, error) {
	rows, err := db.Query(`SELECT wt.id, wt.wallet_id, wt.type, wt.amount, wt.balance_before, wt.balance_after,
		wt.ref_type, wt.ref_id, wt.operator_user_id, wt.note, wt.created_at, m.display_name, l.display_name
		FROM wallet_transactions wt
		JOIN wallets w ON w.id = wt.wallet_id
		JOIN users m ON m.id = w.member_user_id
		JOIN users l ON l.id = w.leader_user_id
		WHERE w.leader_user_id = ? ORDER BY wt.id DESC LIMIT ?`, leaderUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTransactionDetails(rows)
}

func (db *DB) ListTransactionsByMember(memberUserID int64, limit int) ([]TransactionDetail, error) {
	rows, err := db.Query(`SELECT wt.id, wt.wallet_id, wt.type, wt.amount, wt.balance_before, wt.balance_after,
		wt.ref_type, wt.ref_id, wt.operator_user_id, wt.note, wt.created_at, m.display_name, l.display_name
		FROM wallet_transactions wt
		JOIN wallets w ON w.id = wt.wallet_id
		JOIN users m ON m.id = w.member_user_id
		JOIN users l ON l.id = w.leader_user_id
		WHERE w.member_user_id = ? ORDER BY wt.id DESC LIMIT ?`, memberUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTransactionDetails(rows)
}

func scanTransactionDetails(rows *sql.Rows) ([]TransactionDetail, error) {
	var out []TransactionDetail
	for rows.Next() {
		var d TransactionDetail
		var amount, before, after string
		var refID sql.NullInt64
		var note, mName, lName sql.NullString
		if err := rows.Scan(&d.ID, &d.WalletID, &d.Type, &amount, &before, &after,
			&d.RefType, &refID, &d.OperatorUserID, &note, &d.CreatedAt, &mName, &lName); err != nil {
			return nil, err
		}
		var err error
		if d.Amount, err = decimal.NewFromString(amount); err != nil {
			return nil, err
		}
		if d.BalanceBefore, err = decimal.NewFromString(before); err != nil {
			return nil, err
		}
		if d.BalanceAfter, err = decimal.NewFromString(after); err != nil {
			return nil, err
		}
		if refID.Valid {
			d.RefID = &refID.Int64
		}
		d.Note = note.String
		d.MemberName = mName.String
		d.LeaderName = lName.String
		out = append(out, d)
	}
	return out, rows.Err()
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
