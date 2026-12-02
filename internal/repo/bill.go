package repo

import (
	"database/sql"
	"time"

	"github.com/shopspring/decimal"

	"orderDishBot/internal/model"
)

// CreateBill inserts a bill, or refreshes the amount of an existing *unpaid*
// one. A bill that is already paid or waived is left untouched so re-running
// settlement can never rewrite a settled amount.
func (db *DB) CreateBill(tableID, userID int64, amount decimal.Decimal) (int64, error) {
	_, err := db.Exec(`INSERT INTO table_bills(table_id, user_id, amount) VALUES(?,?,?)
		ON DUPLICATE KEY UPDATE amount = IF(status = 'unpaid', VALUES(amount), amount)`,
		tableID, userID, amount.StringFixed(2))
	if err != nil {
		return 0, err
	}
	// LastInsertId is unreliable for ON DUPLICATE KEY UPDATE, so read the row back.
	b, err := db.GetBill(tableID, userID)
	if err != nil {
		return 0, err
	}
	return b.ID, nil
}

const billCols = `id, table_id, user_id, amount, status, paid_at, transaction_id, created_at`

// DeleteUnpaidBillsByTable drops a table's not-yet-charged bills. Used when a
// round is reopened or cancelled after its 应收账单 was generated: a round that
// goes back to collecting, or ends without collection, must not leave phantom
// receivables behind. Paid/waived bills are never touched.
func (db *DB) DeleteUnpaidBillsByTable(tableID int64) error {
	_, err := db.Exec(`DELETE FROM table_bills WHERE table_id = ? AND status = 'unpaid'`, tableID)
	return err
}

func (db *DB) GetBill(tableID, userID int64) (*model.TableBill, error) {
	row := db.QueryRow(`SELECT `+billCols+` FROM table_bills WHERE table_id = ? AND user_id = ?`, tableID, userID)
	return scanBill(row)
}

func (db *DB) GetBillByID(id int64) (*model.TableBill, error) {
	row := db.QueryRow(`SELECT `+billCols+` FROM table_bills WHERE id = ?`, id)
	return scanBill(row)
}

type BillDetail struct {
	model.TableBill
	DisplayName string
	TableName   string
}

func (db *DB) ListBillsByTable(tableID int64) ([]BillDetail, error) {
	rows, err := db.Query(`SELECT b.id, b.table_id, b.user_id, b.amount, b.status, b.paid_at, b.transaction_id, b.created_at,
		u.display_name, dt.name
		FROM table_bills b
		JOIN users u ON u.id = b.user_id
		JOIN dining_tables dt ON dt.id = b.table_id
		WHERE b.table_id = ? ORDER BY u.display_name`, tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBillDetails(rows)
}

func (db *DB) ListBillsByUser(userID int64, limit int) ([]BillDetail, error) {
	rows, err := db.Query(`SELECT b.id, b.table_id, b.user_id, b.amount, b.status, b.paid_at, b.transaction_id, b.created_at,
		u.display_name, dt.name
		FROM table_bills b
		JOIN users u ON u.id = b.user_id
		JOIN dining_tables dt ON dt.id = b.table_id
		WHERE b.user_id = ? ORDER BY b.id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBillDetails(rows)
}

// ListBillsByLeader returns every bill raised across a leader's tables, which
// is what the leader console shows as 应收记录.
func (db *DB) ListBillsByLeader(leaderUserID int64, limit int) ([]BillDetail, error) {
	rows, err := db.Query(`SELECT b.id, b.table_id, b.user_id, b.amount, b.status,
		b.paid_at, b.transaction_id, b.created_at, u.display_name, dt.name
		FROM table_bills b
		JOIN users u ON u.id = b.user_id
		JOIN dining_tables dt ON dt.id = b.table_id
		WHERE dt.leader_user_id = ?
		ORDER BY b.id DESC LIMIT ?`, leaderUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBillDetails(rows)
}

func (db *DB) MarkBillPaid(billID, transactionID int64) error {
	_, err := db.Exec(`UPDATE table_bills SET status = 'paid', paid_at = ?, transaction_id = ? WHERE id = ?`,
		time.Now(), transactionID, billID)
	return err
}

// MarkBillWaived flags a paid bill as refunded/waived so it stops showing as
// an outstanding charge. The status guard only allows this from 'paid' —
// there is nothing to waive on a bill that was never actually charged.
func (db *DB) MarkBillWaived(billID int64) (bool, error) {
	res, err := db.Exec(`UPDATE table_bills SET status = 'waived' WHERE id = ? AND status = 'paid'`, billID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func scanBill(row *sql.Row) (*model.TableBill, error) {
	var b model.TableBill
	var amount string
	var paidAt sql.NullTime
	var txID sql.NullInt64
	if err := row.Scan(&b.ID, &b.TableID, &b.UserID, &amount, &b.Status, &paidAt, &txID, &b.CreatedAt); err != nil {
		return nil, err
	}
	a, err := decimal.NewFromString(amount)
	if err != nil {
		return nil, err
	}
	b.Amount = a
	b.PaidAt = nullTime(paidAt)
	if txID.Valid {
		b.TransactionID = &txID.Int64
	}
	return &b, nil
}

func scanBillDetails(rows *sql.Rows) ([]BillDetail, error) {
	var out []BillDetail
	for rows.Next() {
		var d BillDetail
		var amount string
		var paidAt sql.NullTime
		var txID sql.NullInt64
		var name sql.NullString
		if err := rows.Scan(&d.ID, &d.TableID, &d.UserID, &amount, &d.Status, &paidAt, &txID, &d.CreatedAt,
			&name, &d.TableName); err != nil {
			return nil, err
		}
		a, err := decimal.NewFromString(amount)
		if err != nil {
			return nil, err
		}
		d.Amount = a
		d.PaidAt = nullTime(paidAt)
		if txID.Valid {
			d.TransactionID = &txID.Int64
		}
		d.DisplayName = name.String
		out = append(out, d)
	}
	return out, rows.Err()
}

// Topup requests

func (db *DB) CreateTopupRequest(walletID int64, method model.PayMethod, amount decimal.Decimal,
	photoFileID, note string, submittedBy int64) (int64, error) {
	res, err := db.Exec(`INSERT INTO topup_requests(wallet_id, method, amount, photo_file_id, note, submitted_by, source)
		VALUES(?,?,?,?,?,?,'telegram')`, walletID, string(method), amount.StringFixed(2),
		nullIfEmpty(photoFileID), nullIfEmpty(note), submittedBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateTopupRequestWeb records a top-up submitted from the website, whose
// proof is an uploaded image path rather than a Telegram file id.
func (db *DB) CreateTopupRequestWeb(walletID int64, method model.PayMethod, amount decimal.Decimal,
	proofPath, note string, submittedBy int64) (int64, error) {
	res, err := db.Exec(`INSERT INTO topup_requests(wallet_id, method, amount, proof_path, note, submitted_by, source)
		VALUES(?,?,?,?,?,?,'web')`, walletID, string(method), amount.StringFixed(2),
		nullIfEmpty(proofPath), nullIfEmpty(note), submittedBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateTopupOCR stores the best-effort OCR extraction for a top-up proof.
func (db *DB) UpdateTopupOCR(id int64, text string, amount *decimal.Decimal, reference string) error {
	var amountArg any
	if amount != nil {
		amountArg = amount.StringFixed(2)
	}
	_, err := db.Exec(`UPDATE topup_requests
		SET ocr_text = ?, ocr_amount = ?, ocr_reference = ?, ocr_at = NOW()
		WHERE id = ?`, nullIfEmpty(text), amountArg, nullIfEmpty(reference), id)
	return err
}

const topupCols = `id, wallet_id, method, amount, photo_file_id, proof_path, source, note, submitted_by, submitted_at,
	status, confirmed_by, confirmed_at, reject_reason, ocr_text, ocr_amount, ocr_reference, ocr_at`

func (db *DB) GetTopupRequest(id int64) (*model.TopupRequest, error) {
	row := db.QueryRow(`SELECT `+topupCols+` FROM topup_requests WHERE id = ?`, id)
	var t model.TopupRequest
	var amount string
	var photo, proofPath, source, note, reason, ocrText, ocrAmount, ocrRef sql.NullString
	var confirmedBy sql.NullInt64
	var confirmedAt, ocrAt sql.NullTime
	if err := row.Scan(&t.ID, &t.WalletID, &t.Method, &amount, &photo, &proofPath, &source, &note, &t.SubmittedBy, &t.SubmittedAt,
		&t.Status, &confirmedBy, &confirmedAt, &reason,
		&ocrText, &ocrAmount, &ocrRef, &ocrAt); err != nil {
		return nil, err
	}
	a, err := decimal.NewFromString(amount)
	if err != nil {
		return nil, err
	}
	t.Amount = a
	t.PhotoFileID = photo.String
	t.ProofPath = proofPath.String
	t.Source = source.String
	t.Note = note.String
	t.RejectReason = reason.String
	if confirmedBy.Valid {
		t.ConfirmedBy = &confirmedBy.Int64
	}
	t.ConfirmedAt = nullTime(confirmedAt)
	t.OCRText = ocrText.String
	t.OCRReference = ocrRef.String
	t.OCRAt = nullTime(ocrAt)
	if ocrAmount.Valid {
		if v, err := decimal.NewFromString(ocrAmount.String); err == nil {
			t.OCRAmount = &v
		}
	}
	return &t, nil
}

type TopupDetail struct {
	model.TopupRequest
	MemberName string
}

// ListPendingTopupsByLeader powers the leader's /topups review queue.
func (db *DB) ListPendingTopupsByLeader(leaderUserID int64) ([]TopupDetail, error) {
	rows, err := db.Query(`SELECT tr.id, tr.wallet_id, tr.method, tr.amount, tr.photo_file_id, tr.proof_path, tr.source, tr.note,
		tr.submitted_by, tr.submitted_at, tr.status, tr.confirmed_by, tr.confirmed_at, tr.reject_reason,
		tr.ocr_text, tr.ocr_amount, tr.ocr_reference, tr.ocr_at,
		u.display_name
		FROM topup_requests tr
		JOIN wallets w ON w.id = tr.wallet_id
		JOIN users u ON u.id = w.member_user_id
		WHERE w.leader_user_id = ? AND tr.status = 'pending' ORDER BY tr.submitted_at`, leaderUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTopupDetails(rows)
}

func scanTopupDetails(rows *sql.Rows) ([]TopupDetail, error) {
	var out []TopupDetail
	for rows.Next() {
		var d TopupDetail
		var amount string
		var photo, proofPath, source, note, reason, ocrText, ocrAmount, ocrRef, mName sql.NullString
		var confirmedBy sql.NullInt64
		var confirmedAt, ocrAt sql.NullTime
		if err := rows.Scan(&d.ID, &d.WalletID, &d.Method, &amount, &photo, &proofPath, &source, &note,
			&d.SubmittedBy, &d.SubmittedAt, &d.Status, &confirmedBy, &confirmedAt,
			&reason, &ocrText, &ocrAmount, &ocrRef, &ocrAt, &mName); err != nil {
			return nil, err
		}
		a, err := decimal.NewFromString(amount)
		if err != nil {
			return nil, err
		}
		d.Amount = a
		d.PhotoFileID = photo.String
		d.ProofPath = proofPath.String
		d.Source = source.String
		d.Note = note.String
		d.RejectReason = reason.String
		d.OCRText = ocrText.String
		d.OCRReference = ocrRef.String
		d.OCRAt = nullTime(ocrAt)
		if ocrAmount.Valid {
			if v, err := decimal.NewFromString(ocrAmount.String); err == nil {
				d.OCRAmount = &v
			}
		}
		if confirmedBy.Valid {
			d.ConfirmedBy = &confirmedBy.Int64
		}
		d.ConfirmedAt = nullTime(confirmedAt)
		d.MemberName = mName.String
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListTopupsByLeader returns a leader's top-up history regardless of status,
// so the console can show both the pending queue and what was already handled.
func (db *DB) ListTopupsByLeader(leaderUserID int64, limit int) ([]TopupDetail, error) {
	rows, err := db.Query(`SELECT tr.id, tr.wallet_id, tr.method, tr.amount, tr.photo_file_id, tr.proof_path, tr.source, tr.note,
		tr.submitted_by, tr.submitted_at, tr.status, tr.confirmed_by, tr.confirmed_at, tr.reject_reason,
		tr.ocr_text, tr.ocr_amount, tr.ocr_reference, tr.ocr_at,
		u.display_name
		FROM topup_requests tr
		JOIN wallets w ON w.id = tr.wallet_id
		JOIN users u ON u.id = w.member_user_id
		WHERE w.leader_user_id = ?
		ORDER BY tr.status = 'pending' DESC, tr.id DESC
		LIMIT ?`, leaderUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTopupDetails(rows)
}

// ListTopupsByMember returns a member's own top-up history across all leaders.
func (db *DB) ListTopupsByMember(memberUserID int64, limit int) ([]TopupDetail, error) {
	rows, err := db.Query(`SELECT tr.id, tr.wallet_id, tr.method, tr.amount, tr.photo_file_id, tr.proof_path, tr.source, tr.note,
		tr.submitted_by, tr.submitted_at, tr.status, tr.confirmed_by, tr.confirmed_at, tr.reject_reason,
		tr.ocr_text, tr.ocr_amount, tr.ocr_reference, tr.ocr_at,
		u.display_name
		FROM topup_requests tr
		JOIN wallets w ON w.id = tr.wallet_id
		JOIN users u ON u.id = w.member_user_id
		WHERE w.member_user_id = ?
		ORDER BY tr.id DESC LIMIT ?`, memberUserID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTopupDetails(rows)
}

func (db *DB) ConfirmTopupRequest(id, confirmedBy int64) error {
	_, err := db.Exec(`UPDATE topup_requests SET status = 'confirmed', confirmed_by = ?, confirmed_at = ?
		WHERE id = ? AND status = 'pending'`, confirmedBy, time.Now(), id)
	return err
}

func (db *DB) RejectTopupRequest(id, confirmedBy int64, reason string) error {
	_, err := db.Exec(`UPDATE topup_requests SET status = 'rejected', confirmed_by = ?, confirmed_at = ?, reject_reason = ?
		WHERE id = ? AND status = 'pending'`, confirmedBy, time.Now(), reason, id)
	return err
}

// Restaurant orders

func (db *DB) CreateRestaurantOrder(tableID, restaurantID int64, summary string, total decimal.Decimal) (int64, error) {
	res, err := db.Exec(`INSERT INTO restaurant_orders(table_id, restaurant_id, summary_text, total_amount)
		VALUES(?,?,?,?)`, tableID, restaurantID, summary, total.StringFixed(2))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateSupplementOrder records a post-order supplemental order raised during
// the table's supplement window, flagged separately from the original order
// so /resend and the shop owner's message thread can tell the two apart.
func (db *DB) CreateSupplementOrder(tableID, restaurantID int64, summary string, total decimal.Decimal) (int64, error) {
	res, err := db.Exec(`INSERT INTO restaurant_orders(table_id, restaurant_id, summary_text, total_amount, is_supplement)
		VALUES(?,?,?,?,1)`, tableID, restaurantID, summary, total.StringFixed(2))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const restaurantOrderCols = `id, table_id, restaurant_id, summary_text, total_amount, sent_at, is_supplement`

// ListOrdersByTable returns the orders raised for one table, newest first.
func (db *DB) ListOrdersByTable(tableID int64) ([]model.RestaurantOrder, error) {
	rows, err := db.Query(`SELECT `+restaurantOrderCols+`
		FROM restaurant_orders WHERE table_id = ? ORDER BY id DESC`, tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRestaurantOrders(rows)
}

// UpdateLatestOrderText rewrites the latest non-supplement order snapshot of a
// table, so a corrected resend (e.g. after fixing the delivery address) also
// becomes what /resend and the history show.
func (db *DB) UpdateLatestOrderText(tableID int64, text string) error {
	_, err := db.Exec(`UPDATE restaurant_orders SET summary_text = ?
		WHERE table_id = ? AND is_supplement = 0 ORDER BY id DESC LIMIT 1`, text, tableID)
	return err
}

func (db *DB) ListOrdersByRestaurant(restaurantID int64, limit int) ([]model.RestaurantOrder, error) {
	rows, err := db.Query(`SELECT `+restaurantOrderCols+`
		FROM restaurant_orders WHERE restaurant_id = ? ORDER BY id DESC LIMIT ?`, restaurantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRestaurantOrders(rows)
}

func scanRestaurantOrders(rows *sql.Rows) ([]model.RestaurantOrder, error) {
	var out []model.RestaurantOrder
	for rows.Next() {
		var o model.RestaurantOrder
		var total string
		if err := rows.Scan(&o.ID, &o.TableID, &o.RestaurantID, &o.SummaryText, &total, &o.SentAt, &o.IsSupplement); err != nil {
			return nil, err
		}
		t, err := decimal.NewFromString(total)
		if err != nil {
			return nil, err
		}
		o.TotalAmount = t
		out = append(out, o)
	}
	return out, rows.Err()
}
