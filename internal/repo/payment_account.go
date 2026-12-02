package repo

import (
	"database/sql"

	"orderDishBot/internal/model"
)

const paymentAccountCols = `id, leader_user_id, method, account, account_name,
	qr_path, note, is_active, created_at, updated_at`

// UpsertPaymentAccount stores a leader's receiving account for one method,
// replacing any previous entry for that method.
func (db *DB) UpsertPaymentAccount(a *model.PaymentAccount) error {
	_, err := db.Exec(`INSERT INTO payment_accounts
		(leader_user_id, method, account, account_name, qr_path, note, is_active)
		VALUES(?,?,?,?,?,?,1)
		ON DUPLICATE KEY UPDATE
			account = VALUES(account), account_name = VALUES(account_name),
			qr_path = VALUES(qr_path), note = VALUES(note), is_active = 1`,
		a.LeaderUserID, string(a.Method), nullIfEmpty(a.Account),
		nullIfEmpty(a.AccountName), nullIfEmpty(a.QRPath), nullIfEmpty(a.Note))
	return err
}

func (db *DB) GetPaymentAccount(leaderUserID int64, method model.PayMethod) (*model.PaymentAccount, error) {
	row := db.QueryRow(`SELECT `+paymentAccountCols+` FROM payment_accounts
		WHERE leader_user_id = ? AND method = ? AND is_active = 1`,
		leaderUserID, string(method))
	return scanPaymentAccount(row)
}

func (db *DB) ListPaymentAccounts(leaderUserID int64) ([]model.PaymentAccount, error) {
	rows, err := db.Query(`SELECT `+paymentAccountCols+` FROM payment_accounts
		WHERE leader_user_id = ? AND is_active = 1
		ORDER BY FIELD(method,'gcash','cash','usdt')`, leaderUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.PaymentAccount
	for rows.Next() {
		var a model.PaymentAccount
		var account, name, qr, note sql.NullString
		var active int
		if err := rows.Scan(&a.ID, &a.LeaderUserID, &a.Method, &account,
			&name, &qr, &note, &active, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.Account, a.AccountName = account.String, name.String
		a.QRPath, a.Note = qr.String, note.String
		a.IsActive = active == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

func (db *DB) DeletePaymentAccount(leaderUserID int64, method model.PayMethod) error {
	_, err := db.Exec(`UPDATE payment_accounts SET is_active = 0
		WHERE leader_user_id = ? AND method = ?`, leaderUserID, string(method))
	return err
}

func scanPaymentAccount(row *sql.Row) (*model.PaymentAccount, error) {
	var a model.PaymentAccount
	var account, name, qr, note sql.NullString
	var active int
	if err := row.Scan(&a.ID, &a.LeaderUserID, &a.Method, &account,
		&name, &qr, &note, &active, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return nil, err
	}
	a.Account, a.AccountName = account.String, name.String
	a.QRPath, a.Note = qr.String, note.String
	a.IsActive = active == 1
	return &a, nil
}
