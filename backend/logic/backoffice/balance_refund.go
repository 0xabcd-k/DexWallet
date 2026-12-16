package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/event"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	RefundRealm         Realm = "merchant_refund"
	RefundAwaitingFunds       = "awaiting_funds"
	RefundPending             = "pending"
	RefundRejected            = "rejected"
	RefundCompleted           = "refunded"
	RejectRefund              = "reject"
	actionApplyRefund         = "apply_balance_refund"
	actionReviewRefund        = "review_balance_refund"
)

type ApplyRefund struct {
	OrderNo, PaymentIdx, AmountUSD, Reason string
	Attempt                                int64
}
type ReviewRefund struct {
	RefundIdx, PaymentIdx, AmountUSD, Decision, Reason string
}

func (s *Service) RefundsEnabled() bool { return s.localPaymentsEnabled }

func (m *store) lastRefund(ctx context.Context, orderID int64, lock bool) (row model.MerchantBalanceRefund, err error) {
	q := "SELECT * FROM merchant_balance_refund WHERE order_id=? ORDER BY attempt DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	err = m.conn.QueryRowCtx(ctx, &row, q, orderID)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = nil
	}
	return
}

// Only call after establishing ownership of the order or its original payment.
func (s *Service) LatestBalanceRefund(ctx context.Context, orderID int64) (model.MerchantBalanceRefund, error) {
	return s.store.lastRefund(ctx, orderID, false)
}

// Both writers serialize on the immutable order. A balance receipt, not the
// payment methods offered by the merchant, proves the original funding source.
func (m *store) lockBalanceReceipt(ctx context.Context, orderID int64, amount decimal.Decimal, merchantID int64, no string) (order model.MerchantOrder, payment model.MerchantBalancePayment, err error) {
	err = m.conn.QueryRowCtx(ctx, &order, orderSelect+" WHERE id=? FOR UPDATE", orderID)
	if errors.Is(err, sqlx.ErrNotFound) || err == nil && merchantID != 0 && (order.MerchantId != merchantID || order.OrderNo != no) {
		return order, payment, apperror.New(apperror.NotFound, nil)
	}
	if err != nil {
		return
	}
	if order.State != OrderPaid || !order.AmountUsd.Equal(amount) {
		return order, payment, apperror.New(apperror.Conflict, nil)
	}
	err = m.conn.QueryRowCtx(ctx, &payment, "SELECT * FROM merchant_balance_payment WHERE id=? FOR SHARE", order.Id)
	if errors.Is(err, sqlx.ErrNotFound) || err == nil && !payment.AmountUsd.Equal(order.AmountUsd) {
		return order, payment, apperror.New(apperror.Conflict, nil)
	}
	return
}

func (s *Service) ApplyBalanceRefund(ctx context.Context, in ApplyRefund) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil || !orderNumber.MatchString(in.OrderNo) || !reasonOK(in.Reason) || in.Attempt < 1 {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	amount, err := transfer.ParseAmount(in.AmountUSD)
	if err != nil {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	var applicant Actor
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		p, a, e := s.orderOwner(ctx, m, true)
		applicant = a
		if e != nil {
			return e
		}
		if a.Realm != Merchant || p.MerchantID <= 0 || (p.State != Active && p.State != Paused) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		order, _, e = m.lockBalanceReceipt(ctx, orderID, amount, p.MerchantID, in.OrderNo)
		if e != nil {
			return e
		}
		last, e := m.lastRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		retry := last.Attempt == in.Attempt
		if retry {
			if last.Reason != reason {
				return apperror.New(apperror.Conflict, nil)
			}
			if last.State != RefundAwaitingFunds {
				return nil
			}
		} else if in.Attempt != last.Attempt+1 || last.Id != 0 && last.State != RefundRejected {
			return apperror.New(apperror.Conflict, nil)
		}
		// The held amount is part of the payable until approval, never new money.
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd+?
   WHERE merchant_id=? AND balance_usd-refund_held_usd>=?`, amount, p.MerchantID, amount)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		state := RefundAwaitingFunds
		if n == 1 {
			state = RefundPending
		}
		id := last.Id
		if retry {
			if state == RefundAwaitingFunds {
				return nil
			}
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_balance_refund SET state=? WHERE id=?", state, id)
		} else {
			res, e = tx.ExecCtx(ctx, `INSERT INTO merchant_balance_refund(order_id,attempt,amount_usd,state,reason) VALUES(?,?,?,?,?)`, orderID, in.Attempt, amount, state, reason)
			if e == nil {
				id, e = res.LastInsertId()
			}
		}
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionApplyRefund, RefundRealm, &Account{Id: id}, last.State, state, reason, ResultSuccess)
	})
	if err != nil && applicant.Realm == Merchant && applicant.ID > 0 {
		err = s.failure(ctx, applicant, actionApplyRefund, OrderRealm, &Account{Id: orderID}, reason, err)
	}
	return
}

type BalanceRefundRecord struct {
	ID           int64           `db:"id"`
	MerchantID   int64           `db:"merchant_id"`
	MerchantName string          `db:"merchant_name"`
	OrderID      int64           `db:"order_id"`
	OrderNo      string          `db:"order_no"`
	PayerID      int64           `db:"payer_id"`
	AmountUSD    decimal.Decimal `db:"amount_usd"`
	Attempt      int64           `db:"attempt"`
	State        string          `db:"state"`
	Reason       string          `db:"reason"`
	ReviewReason string          `db:"review_reason"`
	CreatedAt    time.Time       `db:"created_at"`
	ReviewedAt   sql.NullTime    `db:"reviewed_at"`
}

const refundRecordSelect = `SELECT r.id,o.merchant_id,o.merchant_name,r.order_id,o.order_no,p.payer_id,
  r.amount_usd,r.attempt,r.state,r.reason,r.review_reason,r.created_at,r.reviewed_at
  FROM merchant_balance_refund r JOIN merchant_order o ON o.id=r.order_id JOIN merchant_balance_payment p ON p.id=o.id`

func (s *Service) BalanceRefunds(ctx context.Context, a Actor, page int64) (rows []BalanceRefundRecord, err error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, refundRecordSelect+` ORDER BY (r.state=?) DESC,(r.state=?) DESC,r.id DESC LIMIT ? OFFSET ?`, RefundPending, RefundAwaitingFunds, PageSize, (page-1)*PageSize)
	return
}

func (s *Service) ReviewBalanceRefund(ctx context.Context, a Actor, in ReviewRefund) (row BalanceRefundRecord, err error) {
	if !s.RefundsEnabled() {
		return row, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(RefundRealm, in.RefundIdx)
	if err != nil || !reasonOK(in.Reason) || in.Decision != Approve && in.Decision != RejectRefund {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	amount, err := transfer.ParseAmount(in.AmountUSD)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	next := RefundRejected
	if in.Decision == Approve {
		next = RefundCompleted
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		order, payment, e := m.lockBalanceReceipt(ctx, orderID, amount, 0, "")
		if e != nil {
			return e
		}
		r, e := m.lastRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		if r.Id != id || !r.AmountUsd.Equal(amount) {
			return apperror.New(apperror.Conflict, nil)
		}
		if r.State == next && r.ReviewReason == reason {
			return nil
		}
		if r.State != RefundPending && !(r.State == RefundAwaitingFunds && next == RefundRejected) {
			return apperror.New(apperror.Conflict, nil)
		}
		var voucher sql.NullInt64
		debit := decimal.Zero
		if next == RefundCompleted {
			// Lock the USD account before merchant_payable, as payment posting does.
			voucher.Int64, e = s.accounts.Post(ctx, tx, account.Posting{
				Source:            account.Source{Type: account.BusinessMerchantRefund, ID: id, Action: account.ActionPost},
				OriginalVoucherID: payment.VoucherId,
				Entries: []account.Entry{
					{System: account.SystemMerchantPayable, Side: account.SideDebit, Amount: amount},
					account.Credit(payment.PayerId, am.KindUSD, amount),
				},
			})
			if e != nil {
				return e
			}
			voucher.Valid = true
			debit = amount
		}
		if r.State == RefundPending {
			result, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd-?,balance_usd=balance_usd-?
    WHERE merchant_id=? AND refund_held_usd>=? AND balance_usd>=?`, amount, debit, order.MerchantId, amount, amount)
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return errors.New("missing merchant refund reservation")
			}
		}
		_, e = tx.ExecCtx(ctx, `UPDATE merchant_balance_refund SET state=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(6),voucher_id=? WHERE id=?`, next, reason, voucher, id)
		if e != nil {
			return e
		}
		if next == RefundCompleted {
			if e = event.AppendMerchantRefund(ctx, tx, orderID, id, event.MerchantPayment{MerchantID: order.MerchantId, PayerID: payment.PayerId, VoucherID: voucher.Int64, AmountUSD: amount.StringFixed(2)}); e != nil {
				return e
			}
		}
		return s.audit(ctx, m, a, actionReviewRefund, RefundRealm, &Account{Id: id}, r.State, next, reason, ResultSuccess)
	})
	if err != nil {
		return row, s.failure(ctx, a, actionReviewRefund, RefundRealm, &Account{Id: id}, reason, err)
	}
	err = s.store.conn.QueryRowCtx(ctx, &row, refundRecordSelect+" WHERE r.id=?", id)
	return
}
