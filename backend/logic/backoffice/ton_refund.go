package backoffice

import (
	"context"
	"errors"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TONRefundRealm          Realm = "ton_refund"
	TONRefundFeeRealm       Realm = "ton_refund_fee"
	TONRefundQuoted               = "quoted"
	TONRefundApproved             = "approved"
	TONRefundPaying               = "paying"
	TONRefundFeeReview            = "fee_review"
	TONRefundRetryReady           = "retry_ready"
	TONRefundExhausted            = "exhausted"
	TONFeeMerchant                = "merchant"
	TONFeePlatform                = "platform"
	actionApplyTONRefund          = "apply_ton_refund"
	actionReviewTONRefund         = "review_ton_refund"
	actionIncreaseTONRefund       = "increase_ton_refund"
)

func tonRefundFeeUSD(network, funding int64, rate decimal.Decimal) decimal.Decimal {
	return decimal.New(network, -9).Add(decimal.New(funding, -9)).Mul(rate).Truncate(2)
}

func tonRefundHold(r model.MerchantTonRefund) decimal.Decimal {
	return r.BalanceUsd.Add(r.PrincipalUsd).Add(r.FeeCapUsd)
}

type ApplyTONRefund struct {
	BalanceUSD                                                           string
	PrincipalUSDT, RefundUSDPerUSDT, FundingCapTON                       string
	OrderNo, QuoteIdx, PaymentIdx, Reason                                string
	PrincipalTON, PrincipalUSD, RefundUSDPerTON, FeeCapTON, FeeBudgetUSD string
}

type ReviewTONRefund struct {
	RefundIdx, PaymentIdx, ExpectedState, Decision, Reason string
}

func (m *store) lastTONRefund(ctx context.Context, orderID int64, lock bool) (r model.MerchantTonRefund, err error) {
	q := "SELECT * FROM merchant_ton_refund WHERE order_id=? AND state<>? ORDER BY id DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	err = m.conn.QueryRowCtx(ctx, &r, q, orderID, TONRefundQuoted)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = nil
	}
	return
}

func (s *Service) LatestTONRefund(ctx context.Context, orderID int64) (model.MerchantTonRefund, error) {
	return s.store.lastTONRefund(ctx, orderID, false)
}

func (m *store) verifyTONSource(ctx context.Context, codec *idcodec.Codec, order model.MerchantOrder, r model.MerchantTonRefund) (deposit.MerchantTONRefundSource, error) {
	idx, err := codec.Encode(order.Id)
	if err != nil {
		return deposit.MerchantTONRefundSource{}, err
	}
	asset, principal, price := chainassets.TONTestnetNative, decimal.New(r.PrincipalNano, -9), r.UsdPerTon
	if r.PrincipalUsdtAtoms > 0 {
		asset, principal, price = chainassets.TONDepositTestUSDT, decimal.New(r.PrincipalUsdtAtoms, -6), r.UsdPerUsdt
	}
	source, err := deposit.ReadMerchantTONRefundSource(ctx, m.conn, order, idx, asset)
	if err != nil {
		return source, err
	}
	rate, err := decimal.NewFromString(r.UsdPerTon)
	payRate, parseErr := decimal.NewFromString(price)
	if err != nil || parseErr != nil || !payRate.IsPositive() || !rate.IsPositive() || r.PaymentHash != source.PaymentHash || r.Sender != source.Sender || r.Recipient != source.Recipient ||
		r.CombinedTonId != order.CombinedTonId || !r.BalanceUsd.Equal(source.BalanceUSD) ||
		!principal.Equal(source.Principal) || !r.PrincipalUsd.Equal(source.Principal.Mul(payRate).Truncate(2)) ||
		!r.FeeCapUsd.Equal(tonRefundFeeUSD(r.FeeCapNano, r.FundingCapNano, rate)) {
		return source, apperror.New(apperror.Conflict, errors.New("TON refund differs from authorized payment"))
	}
	return source, nil
}

func (s *Service) ApplyTONRefund(ctx context.Context, in ApplyTONRefund) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil || !orderNumber.MatchString(in.OrderNo) || !reasonOK(in.Reason) {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	id, err := s.Decode(TONRefundRealm, in.QuoteIdx)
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
		order, e = m.lockRefundOrder(ctx, orderID)
		if e != nil {
			return e
		}
		if order.MerchantId != p.MerchantID || order.OrderNo != in.OrderNo {
			return apperror.New(apperror.NotFound, nil)
		}
		last, e := m.lastTONRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		var r model.MerchantTonRefund
		e = m.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_ton_refund WHERE id=? AND order_id=? FOR UPDATE", id, orderID)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, nil)
		}
		if e != nil {
			return e
		}
		rate, parseErr := decimal.NewFromString(r.UsdPerTon)
		enabled := s.tonRefunds
		balance := ""
		principalTON, principalUSDT, funding := "", "", ""
		if r.PrincipalUsdtAtoms > 0 {
			enabled = s.tonUSDTRefunds
			principalUSDT = decimal.New(r.PrincipalUsdtAtoms, -6).String()
			funding = decimal.New(r.OriginalFundingNano, -9).String()
		} else {
			principalTON = decimal.New(r.PrincipalNano, -9).String()
		}
		if r.CombinedTonId.Valid {
			balance = r.BalanceUsd.StringFixed(2)
			if r.PrincipalUsdtAtoms > 0 {
				enabled = s.combinedTONUSDTRefunds
			} else {
				enabled = s.combinedTONRefunds
			}
		}
		if parseErr != nil || in.BalanceUSD != balance || in.PrincipalTON != principalTON || in.PrincipalUSDT != principalUSDT || in.FundingCapTON != funding || in.RefundUSDPerUSDT != r.UsdPerUsdt || in.RefundUSDPerTON != r.UsdPerTon ||
			in.PrincipalUSD != r.PrincipalUsd.StringFixed(2) || in.FeeCapTON != decimal.New(r.OriginalCapNano, -9).String() ||
			in.FeeBudgetUSD != tonRefundFeeUSD(r.OriginalCapNano, r.OriginalFundingNano, rate).StringFixed(2) {
			return apperror.New(apperror.Conflict, nil)
		}
		if last.Id == id && r.Reason == reason {
			return nil
		}
		// Disabling new requests must not interrupt an existing refund.
		if !enabled {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		// Quotes issued before a rejected attempt must not authorize a second refund.
		if r.State != TONRefundQuoted || last.Id != r.PreviousId || last.Id != 0 && last.State != RefundRejected {
			return apperror.New(apperror.Conflict, nil)
		}
		if _, e = m.verifyTONSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
			return e
		}
		total := tonRefundHold(r)
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd+?
 WHERE merchant_id=? AND balance_usd-refund_held_usd>=?`, total, p.MerchantID, total)
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
		res, e = tx.ExecCtx(ctx, `UPDATE merchant_ton_refund SET state=?,active_order_id=order_id,reason=?,submitted_at=UTC_TIMESTAMP(6)
 WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(6)`, RefundPending, reason, id, TONRefundQuoted)
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return apperror.New(apperror.Conflict, errors.New("expired merchant TON refund"))
		}
		return s.audit(ctx, m, a, actionApplyTONRefund, TONRefundRealm, &Account{Id: id}, r.State, RefundPending, reason, ResultSuccess)
	})
	if err != nil && applicant.Realm == Merchant && applicant.ID > 0 {
		err = s.failure(ctx, applicant, actionApplyTONRefund, OrderRealm, &Account{Id: orderID}, reason, err)
	}
	return
}

type TONRefundRecord struct {
	model.MerchantTonRefund
	MerchantID   int64  `db:"merchant_id"`
	MerchantName string `db:"merchant_name"`
	OrderNo      string `db:"order_no"`
}

const tonRefundSelect = `SELECT r.*,o.merchant_id,o.merchant_name,o.order_no
 FROM merchant_ton_refund r JOIN merchant_order o ON r.order_id=o.id`

func (s *Service) TONRefunds(ctx context.Context, a Actor, page int64) (rows []TONRefundRecord, err error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, tonRefundSelect+` WHERE r.state<>? ORDER BY (r.state=?) DESC,r.id DESC LIMIT ? OFFSET ?`, TONRefundQuoted, RefundPending, PageSize, (page-1)*PageSize)
	return
}

func (s *Service) ReviewTONRefund(ctx context.Context, a Actor, in ReviewTONRefund) (row TONRefundRecord, err error) {
	if !s.RefundsEnabled() {
		return row, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(TONRefundRealm, in.RefundIdx)
	if err != nil || !reasonOK(in.Reason) || in.Decision != Approve && in.Decision != RejectRefund ||
		in.ExpectedState != RefundPending && !(in.ExpectedState == TONRefundApproved && in.Decision == RejectRefund) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	next := RefundRejected
	if in.Decision == Approve {
		next = TONRefundApproved
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		order, e := m.lockRefundOrder(ctx, orderID)
		if e != nil {
			return e
		}
		r, e := m.lastTONRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		if r.Id != id {
			return apperror.New(apperror.Conflict, nil)
		}
		if r.State == next && r.ReviewReason == reason {
			return nil
		}
		if r.State != in.ExpectedState {
			return apperror.New(apperror.Conflict, nil)
		}
		var active any
		total := tonRefundHold(r)
		if next == TONRefundApproved {
			if _, e = m.verifyTONSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
				return e
			}
			var held bool
			if e = m.conn.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", total, order.MerchantId); e != nil {
				return e
			}
			if !held {
				return errors.New("missing merchant TON refund reservation")
			}
			active = orderID
		} else {
			res, e := tx.ExecCtx(ctx, "UPDATE merchant_payable SET refund_held_usd=refund_held_usd-? WHERE merchant_id=? AND refund_held_usd>=?", total, order.MerchantId, total)
			if e != nil {
				return e
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return errors.New("missing merchant TON refund reservation")
			}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_ton_refund SET state=?,active_order_id=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(6) WHERE id=?", next, active, reason, id)
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionReviewTONRefund, TONRefundRealm, &Account{Id: id}, r.State, next, reason, ResultSuccess)
	})
	if err != nil {
		return row, s.failure(ctx, a, actionReviewTONRefund, TONRefundRealm, &Account{Id: id}, reason, err)
	}
	err = s.store.conn.QueryRowCtx(ctx, &row, tonRefundSelect+" WHERE r.id=?", id)
	return
}
