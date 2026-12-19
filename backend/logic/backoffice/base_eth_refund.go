package backoffice

import (
	"context"
	"errors"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	BaseRefundRealm          Realm = "base_refund"
	BaseRefundFeeRealm       Realm = "base_refund_fee"
	BaseRefundQuoted               = "quoted"
	BaseRefundApproved             = "approved"
	BaseRefundPaying               = "paying"
	BaseRefundFeeReview            = "fee_review"
	BaseRefundRetryReady           = "retry_ready"
	BaseRefundExhausted            = "exhausted"
	BaseFeeMerchant                = "merchant"
	BaseFeePlatform                = "platform"
	actionApplyBaseRefund          = "apply_base_refund"
	actionReviewBaseRefund         = "review_base_refund"
	actionIncreaseBaseRefund       = "increase_base_refund"
)

func (s *Service) merchantRefundAvailable(ctx context.Context, merchant int64) (decimal.Decimal, error) {
	var v struct {
		Available decimal.Decimal `db:"available"`
	}
	err := s.store.conn.QueryRowCtx(ctx, &v, "SELECT balance_usd-refund_held_usd AS available FROM merchant_payable WHERE merchant_id=?", merchant)
	return v.Available, err
}

func baseFeeUSD(wei, rate decimal.Decimal) decimal.Decimal {
	return wei.Shift(-18).Mul(rate).Truncate(2)
}

func baseRefundHold(r model.MerchantBaseRefund) decimal.Decimal {
	return r.BalanceUsd.Add(r.PrincipalUsd).Add(r.FeeCapUsd)
}

// BaseRefundPrincipal returns exactly one principal in the payment asset.
func BaseRefundPrincipal(r model.MerchantBaseRefund) (eth, usdc string) {
	switch r.AssetId {
	case baseusdc.AssetID:
		return "", r.PrincipalAtoms.Shift(-6).String()
	case chainassets.BaseSepoliaETH:
		return r.PrincipalAtoms.Shift(-18).String(), ""
	}
	return "", ""
}

type ApplyBaseRefund struct {
	BalanceUSD                                string
	OrderNo, QuoteIdx, PaymentIdx, Reason     string
	PrincipalETH, PrincipalUSDC, PrincipalUSD string
	RefundUSDPerUSDC, RefundUSDPerETH         string
	FeeCapETH, FeeBudgetUSD                   string
}

type ReviewBaseRefund struct {
	RefundIdx, PaymentIdx, ExpectedState, Decision, Reason string
}

func (m *store) lastBaseRefund(ctx context.Context, orderID int64, lock bool) (r model.MerchantBaseRefund, err error) {
	q := "SELECT * FROM merchant_base_refund WHERE order_id=? AND state<>? ORDER BY id DESC LIMIT 1"
	if lock {
		q += " FOR UPDATE"
	}
	err = m.conn.QueryRowCtx(ctx, &r, q, orderID, BaseRefundQuoted)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = nil
	}
	return
}

func (s *Service) LatestBaseRefund(ctx context.Context, orderID int64) (model.MerchantBaseRefund, error) {
	return s.store.lastBaseRefund(ctx, orderID, false)
}

func (m *store) verifyBaseSource(ctx context.Context, codec *idcodec.Codec, order model.MerchantOrder, r model.MerchantBaseRefund) (deposit.MerchantBaseRefundSource, error) {
	idx, err := codec.Encode(order.Id)
	if err != nil {
		return deposit.MerchantBaseRefundSource{}, err
	}
	source, err := deposit.ReadMerchantBaseRefundSource(ctx, m.conn, order, idx, r.AssetId)
	if err != nil {
		return source, err
	}
	rate, err := decimal.NewFromString(r.UsdPerEth)
	if err != nil || !rate.IsPositive() || (r.AssetId == chainassets.BaseSepoliaETH && r.UsdPerUsdc != "") {
		return source, apperror.New(apperror.Conflict, errors.New("invalid Base refund rate"))
	}
	assetRate := rate
	if r.AssetId == baseusdc.AssetID {
		assetRate, err = decimal.NewFromString(r.UsdPerUsdc)
	}
	if err != nil || !assetRate.IsPositive() || r.CombinedBaseId != order.CombinedBaseId || !r.BalanceUsd.Equal(source.BalanceUSD) ||
		r.PaymentHash != source.PaymentHash || r.Sender != strings.ToLower(source.Snapshot.FeePayer) ||
		r.Recipient != strings.ToLower(source.Snapshot.WalletAddress) || !r.PrincipalAtoms.Equal(source.PrincipalAtoms) ||
		!r.PrincipalUsd.Equal(source.Principal.Mul(assetRate).Truncate(2)) || !r.FeeCapUsd.Equal(baseFeeUSD(r.FeeCapWei, rate)) {
		return source, apperror.New(apperror.Conflict, errors.New("Base refund differs from authorized payment"))
	}
	return source, nil
}

func (s *Service) ApplyBaseRefund(ctx context.Context, in ApplyBaseRefund) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil || !orderNumber.MatchString(in.OrderNo) || !reasonOK(in.Reason) {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	id, err := s.Decode(BaseRefundRealm, in.QuoteIdx)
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
		last, e := m.lastBaseRefund(ctx, orderID, true)
		if e != nil {
			return e
		}
		var r model.MerchantBaseRefund
		e = m.conn.QueryRowCtx(ctx, &r, "SELECT * FROM merchant_base_refund WHERE id=? AND order_id=? FOR UPDATE", id, orderID)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, nil)
		}
		if e != nil {
			return e
		}
		rate, parseErr := decimal.NewFromString(r.UsdPerEth)
		eth, usdc := BaseRefundPrincipal(r)
		balance := ""
		if r.CombinedBaseId.Valid {
			balance = r.BalanceUsd.StringFixed(2)
		}
		if parseErr != nil || in.BalanceUSD != balance || in.PrincipalETH != eth || in.PrincipalUSDC != usdc || in.RefundUSDPerUSDC != r.UsdPerUsdc || in.RefundUSDPerETH != r.UsdPerEth ||
			in.PrincipalUSD != r.PrincipalUsd.StringFixed(2) || in.FeeCapETH != r.OriginalCapWei.Shift(-18).String() ||
			in.FeeBudgetUSD != baseFeeUSD(r.OriginalCapWei, rate).StringFixed(2) {
			return apperror.New(apperror.Conflict, nil)
		}
		if last.Id == id && r.Reason == reason {
			return nil
		}
		// Disabling new requests must not interrupt an existing refund.
		if !s.baseRefundEnabled(r.AssetId, r.CombinedBaseId.Valid) {
			return apperror.New(apperror.ServiceUnavailable, nil)
		}
		// Quotes issued before a rejected attempt must not authorize a second refund.
		if r.State != BaseRefundQuoted || last.Id != r.PreviousId || last.Id != 0 && last.State != RefundRejected {
			return apperror.New(apperror.Conflict, nil)
		}
		if _, e = m.verifyBaseSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
			return e
		}
		total := baseRefundHold(r)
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
		res, e = tx.ExecCtx(ctx, `UPDATE merchant_base_refund SET state=?,active_order_id=order_id,reason=?,submitted_at=UTC_TIMESTAMP(6)
 WHERE id=? AND state=? AND expires_at>UTC_TIMESTAMP(6)`, RefundPending, reason, id, BaseRefundQuoted)
		if e != nil {
			return e
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return apperror.New(apperror.Conflict, errors.New("expired merchant Base refund"))
		}
		return s.audit(ctx, m, a, actionApplyBaseRefund, BaseRefundRealm, &Account{Id: id}, r.State, RefundPending, reason, ResultSuccess)
	})
	if err != nil && applicant.Realm == Merchant && applicant.ID > 0 {
		err = s.failure(ctx, applicant, actionApplyBaseRefund, OrderRealm, &Account{Id: orderID}, reason, err)
	}
	return
}

type BaseRefundRecord struct {
	model.MerchantBaseRefund
	MerchantID   int64  `db:"merchant_id"`
	MerchantName string `db:"merchant_name"`
	OrderNo      string `db:"order_no"`
}

const baseRefundSelect = `SELECT r.*,o.merchant_id,o.merchant_name,o.order_no
 FROM merchant_base_refund r JOIN merchant_order o ON r.order_id=o.id`

func (s *Service) BaseRefunds(ctx context.Context, a Actor, page int64) (rows []BaseRefundRecord, err error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, baseRefundSelect+` WHERE r.state<>? ORDER BY (r.state=?) DESC,r.id DESC LIMIT ? OFFSET ?`, BaseRefundQuoted, RefundPending, PageSize, (page-1)*PageSize)
	return
}

func (s *Service) ReviewBaseRefund(ctx context.Context, a Actor, in ReviewBaseRefund) (row BaseRefundRecord, err error) {
	if !s.RefundsEnabled() {
		return row, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(BaseRefundRealm, in.RefundIdx)
	if err != nil || !reasonOK(in.Reason) || in.Decision != Approve && in.Decision != RejectRefund ||
		in.ExpectedState != RefundPending && !(in.ExpectedState == BaseRefundApproved && in.Decision == RejectRefund) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	orderID, err := s.Decode(PaymentRealm, in.PaymentIdx)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	reason := strings.TrimSpace(in.Reason)
	next := RefundRejected
	if in.Decision == Approve {
		next = BaseRefundApproved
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
		r, e := m.lastBaseRefund(ctx, orderID, true)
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
		total := baseRefundHold(r)
		if next == BaseRefundApproved {
			if _, e = m.verifyBaseSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
				return e
			}
			var held bool
			if e = m.conn.QueryRowCtx(ctx, &held, "SELECT refund_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", total, order.MerchantId); e != nil {
				return e
			}
			if !held {
				return errors.New("missing merchant Base refund reservation")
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
				return errors.New("missing merchant Base refund reservation")
			}
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_base_refund SET state=?,active_order_id=?,review_reason=?,reviewed_at=UTC_TIMESTAMP(6) WHERE id=?", next, active, reason, id)
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionReviewBaseRefund, BaseRefundRealm, &Account{Id: id}, r.State, next, reason, ResultSuccess)
	})
	if err != nil {
		return row, s.failure(ctx, a, actionReviewBaseRefund, BaseRefundRealm, &Account{Id: id}, reason, err)
	}
	err = s.store.conn.QueryRowCtx(ctx, &row, baseRefundSelect+" WHERE r.id=?", id)
	return
}
