package backoffice

import (
	"context"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BaseRefundFeeConsent struct {
	QuoteIdx, PaymentIdx, RefundIdx, PayoutHash                               string
	PreviousCapETH, FeeCapETH, FeeCapUSD, AddedETH, AddedUSD, RefundUSDPerETH string
}

type BaseRefundFeePreview struct {
	BaseRefundFeeConsent
	ShortfallUSD string
	ExpiresAt    int64
}

func canIncreaseBaseFee(r model.MerchantBaseRefund) bool {
	return r.PayoutId.Valid && (r.State == BaseRefundRetryReady || r.State == BaseRefundExhausted)
}

func baseConsent(q model.MerchantBaseRefundFee, rate decimal.Decimal, payment, refund, hash, idx string) BaseRefundFeeConsent {
	return BaseRefundFeeConsent{QuoteIdx: idx, PaymentIdx: payment, RefundIdx: refund, PayoutHash: hash,
		PreviousCapETH: q.PreviousWei.Shift(-18).String(), FeeCapETH: q.CapWei.Shift(-18).String(), FeeCapUSD: q.CapUsd.StringFixed(2),
		AddedETH: q.CapWei.Sub(q.PreviousWei).Shift(-18).String(), AddedUSD: q.CapUsd.Sub(baseFeeUSD(q.PreviousWei, rate)).StringFixed(2), RefundUSDPerETH: rate.String()}
}

// The original rate and principal stay fixed. Only the difference in cumulative
// USD caps is reserved, including when a positive wei increase rounds to zero.
func (s *Service) PreviewBaseRefundFee(ctx context.Context, chain *chainassets.Service, no string) (BaseRefundFeePreview, error) {
	var empty BaseRefundFeePreview
	if !s.RefundsEnabled() {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	o, err := s.refundOrder(ctx, no)
	if err != nil {
		return empty, err
	}
	r, err := s.LatestBaseRefund(ctx, o.Id)
	if err != nil {
		return empty, err
	}
	if !canIncreaseBaseFee(r) {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	source, err := s.store.verifyBaseSource(ctx, s.codecs[OrderRealm], o, r)
	if err != nil {
		return empty, err
	}
	plan, err := chain.EstimateMerchantBaseETHRefund(ctx, o.MerchantId, source.Snapshot, source.Principal)
	if err != nil {
		return empty, err
	}
	payment, err := s.Idx(PaymentRealm, o.Id)
	if err != nil {
		return empty, err
	}
	refund, err := s.Idx(BaseRefundRealm, r.Id)
	if err != nil {
		return empty, err
	}
	rate, err := decimal.NewFromString(r.UsdPerEth)
	if err != nil {
		return empty, err
	}
	available, err := s.baseRefundAvailable(ctx, o.MerchantId)
	if err != nil {
		return empty, err
	}
	capWei := decimal.Max(r.FeeCapWei, r.MerchantWei.Add(decimal.RequireFromString(plan.Fee.BudgetETH).Shift(18)))
	q := model.MerchantBaseRefundFee{RefundId: r.Id, PayoutId: r.PayoutId.Int64, PreviousWei: r.FeeCapWei, CapWei: capWei, CapUsd: baseFeeUSD(capWei, rate), ExpiresAt: plan.Expires.UTC().Truncate(time.Millisecond)}
	short := decimal.Max(decimal.Zero, q.CapUsd.Sub(r.FeeCapUsd).Sub(available))
	out := BaseRefundFeePreview{BaseRefundFeeConsent: baseConsent(q, rate, payment, refund, r.PayoutHash, ""), ShortfallUSD: short.StringFixed(2), ExpiresAt: q.ExpiresAt.UnixMilli()}
	if !short.IsZero() || capWei.Equal(r.FeeCapWei) {
		return out, nil
	}
	res, err := model.NewMerchantBaseRefundFeeModel(s.store.conn).Insert(ctx, &q)
	if err != nil {
		return empty, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return empty, err
	}
	out.QuoteIdx, err = s.Idx(BaseRefundFeeRealm, id)
	return out, err
}

func (s *Service) AuthorizeBaseRefundFee(ctx context.Context, no string, in BaseRefundFeeConsent) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, e1 := s.Decode(BaseRefundFeeRealm, in.QuoteIdx)
	payment, e2 := s.Decode(PaymentRealm, in.PaymentIdx)
	refund, e3 := s.Decode(BaseRefundRealm, in.RefundIdx)
	if e1 != nil || e2 != nil || e3 != nil || !orderNumber.MatchString(no) {
		return order, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		owner, actor, e := s.orderOwner(ctx, m, true)
		if e != nil {
			return e
		}
		if actor.Realm != Merchant || owner.MerchantID <= 0 || (owner.State != Active && owner.State != Paused) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		order, e = m.lockRefundOrder(ctx, payment)
		if e != nil {
			return e
		}
		if order.MerchantId != owner.MerchantID || order.OrderNo != no {
			return apperror.New(apperror.NotFound, nil)
		}
		r, e := m.lastBaseRefund(ctx, payment, true)
		if e != nil {
			return e
		}
		if r.Id != refund {
			return apperror.New(apperror.Conflict, nil)
		}
		var q struct {
			model.MerchantBaseRefundFee
			Hash string `db:"tx_hash"`
		}
		e = tx.QueryRowCtx(ctx, &q, `SELECT f.*,p.tx_hash FROM merchant_base_refund_fee f JOIN base_payout p ON p.id=f.payout_id WHERE f.id=? AND refund_id=? FOR UPDATE`, id, refund)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return e
		}
		rate, e := decimal.NewFromString(r.UsdPerEth)
		if e != nil {
			return e
		}
		if in != baseConsent(q.MerchantBaseRefundFee, rate, in.PaymentIdx, in.RefundIdx, q.Hash, in.QuoteIdx) {
			return apperror.New(apperror.Conflict, nil)
		}
		if q.AuthorizedAt.Valid {
			return nil
		}
		if !canIncreaseBaseFee(r) || q.PayoutId != r.PayoutId.Int64 || q.Hash != r.PayoutHash || !q.PreviousWei.Equal(r.FeeCapWei) || !q.CapUsd.Equal(baseFeeUSD(q.CapWei, rate)) {
			return apperror.New(apperror.Conflict, nil)
		}
		if _, e = m.verifyBaseSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
			return e
		}
		add := q.CapUsd.Sub(r.FeeCapUsd)
		if add.IsPositive() {
			res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET refund_held_usd=refund_held_usd+? WHERE merchant_id=? AND balance_usd-refund_held_usd>=?`, add, order.MerchantId, add)
			if e != nil {
				return e
			}
			if n, e := res.RowsAffected(); e != nil {
				return e
			} else if n != 1 {
				return apperror.New(apperror.InsufficientBalance, nil)
			}
		}
		res, e := tx.ExecCtx(ctx, "UPDATE merchant_base_refund_fee SET authorized_by=?,authorized_at=UTC_TIMESTAMP(6) WHERE id=? AND authorized_at IS NULL AND expires_at>UTC_TIMESTAMP(6)", actor.ID, id)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return apperror.New(apperror.Conflict, nil)
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_base_refund SET fee_cap_wei=?,fee_cap_usd=?,state=? WHERE id=?", q.CapWei, q.CapUsd, BaseRefundRetryReady, r.Id); e != nil {
			return e
		}
		return s.audit(ctx, m, actor, actionIncreaseBaseRefund, BaseRefundRealm, &Account{Id: r.Id}, r.State, BaseRefundRetryReady, in.PayoutHash, ResultSuccess)
	})
	return
}
