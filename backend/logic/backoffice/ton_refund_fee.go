package backoffice

import (
	"context"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"

	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type TONRefundFeeEstimator interface {
	TONRefundEstimator
	TONUSDTRefundEstimator
}

type TONRefundFeeConsent struct {
	PreviousFundingTON, FundingCapTON, AddedFundingTON                        string
	QuoteIdx, PaymentIdx, RefundIdx, BodyHash                                 string
	PreviousCapTON, FeeCapTON, FeeCapUSD, AddedTON, AddedUSD, RefundUSDPerTON string
}

type TONRefundFeePreview struct {
	TONRefundFeeConsent
	ShortfallUSD string
	ExpiresAt    int64
}

func canIncreaseTONFee(r model.MerchantTonRefund) bool {
	return r.State == TONRefundApproved || r.State == TONRefundRetryReady || r.State == TONRefundExhausted
}

func tonConsent(q model.MerchantTonRefundFee, rate decimal.Decimal, payment, refund, hash, idx string, jetton bool) TONRefundFeeConsent {
	out := TONRefundFeeConsent{QuoteIdx: idx, PaymentIdx: payment, RefundIdx: refund, BodyHash: hash,
		PreviousCapTON: decimal.New(q.PreviousNano, -9).String(), FeeCapTON: decimal.New(q.CapNano, -9).String(), FeeCapUSD: q.CapUsd.StringFixed(2),
		AddedTON: decimal.New(q.CapNano-q.PreviousNano, -9).String(), AddedUSD: q.CapUsd.Sub(tonRefundFeeUSD(q.PreviousNano, q.PreviousFundingNano, rate)).StringFixed(2), RefundUSDPerTON: rate.String()}
	if jetton {
		out.PreviousFundingTON = decimal.New(q.PreviousFundingNano, -9).String()
		out.FundingCapTON = decimal.New(q.FundingCapNano, -9).String()
		out.AddedFundingTON = decimal.New(q.FundingCapNano-q.PreviousFundingNano, -9).String()
	}
	return out
}

// The original rate and principal stay fixed. Only the difference in cumulative
// USD caps is reserved, including when a positive nanoton increase rounds to zero.
func (s *Service) PreviewTONRefundFee(ctx context.Context, chain TONRefundFeeEstimator, no string) (TONRefundFeePreview, error) {
	var empty TONRefundFeePreview
	if !s.RefundsEnabled() {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	o, err := s.refundOrder(ctx, no)
	if err != nil {
		return empty, err
	}
	r, err := s.LatestTONRefund(ctx, o.Id)
	if err != nil {
		return empty, err
	}
	if !canIncreaseTONFee(r) {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	source, err := s.store.verifyTONSource(ctx, s.codecs[OrderRealm], o, r)
	if err != nil {
		return empty, err
	}
	var gas, funding decimal.Decimal
	var expires int64
	if r.PrincipalUsdtAtoms > 0 {
		plan, e := chain.EstimateMerchantTONUSDTRefund(ctx, o.MerchantId, source.Snapshot)
		if e != nil {
			return empty, e
		}
		gas, funding, expires = plan.NetworkCap, plan.FundingCap, plan.ExpiresAt
	} else {
		plan, e := chain.EstimateMerchantTONRefund(ctx, o.MerchantId, source.Snapshot)
		if e != nil {
			return empty, e
		}
		gas, expires = plan.Cap, plan.ExpiresAt
	}
	payment, err := s.Idx(PaymentRealm, o.Id)
	if err != nil {
		return empty, err
	}
	refund, err := s.Idx(TONRefundRealm, r.Id)
	if err != nil {
		return empty, err
	}
	rate, err := decimal.NewFromString(r.UsdPerTon)
	if err != nil {
		return empty, err
	}
	available, err := s.merchantRefundAvailable(ctx, o.MerchantId)
	if err != nil {
		return empty, err
	}
	reserve := funding.Shift(9).BigInt()
	needed := gas.Shift(9).Add(decimal.NewFromInt(r.MerchantNano)).BigInt()
	if !needed.IsInt64() || !reserve.IsInt64() {
		return empty, errors.New("TON refund exceeds fee range")
	}
	capNano := max(r.FeeCapNano, needed.Int64())
	fundingCap := max(r.FundingCapNano, reserve.Int64())
	q := model.MerchantTonRefundFee{PreviousFundingNano: r.FundingCapNano, FundingCapNano: fundingCap, RefundId: r.Id, BodyHash: r.BodyHash, PreviousNano: r.FeeCapNano, CapNano: capNano, CapUsd: tonRefundFeeUSD(capNano, fundingCap, rate), ExpiresAt: time.UnixMilli(expires).UTC()}
	short := decimal.Max(decimal.Zero, q.CapUsd.Sub(r.FeeCapUsd).Sub(available))
	out := TONRefundFeePreview{TONRefundFeeConsent: tonConsent(q, rate, payment, refund, r.BodyHash, "", r.PrincipalUsdtAtoms > 0), ShortfallUSD: short.StringFixed(2), ExpiresAt: q.ExpiresAt.UnixMilli()}
	if !short.IsZero() || (capNano == r.FeeCapNano && fundingCap == r.FundingCapNano) {
		return out, nil
	}
	res, err := model.NewMerchantTonRefundFeeModel(s.store.conn).Insert(ctx, &q)
	if err != nil {
		return empty, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return empty, err
	}
	out.QuoteIdx, err = s.Idx(TONRefundFeeRealm, id)
	return out, err
}

func (s *Service) AuthorizeTONRefundFee(ctx context.Context, no string, in TONRefundFeeConsent) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, e1 := s.Decode(TONRefundFeeRealm, in.QuoteIdx)
	payment, e2 := s.Decode(PaymentRealm, in.PaymentIdx)
	refund, e3 := s.Decode(TONRefundRealm, in.RefundIdx)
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
		r, e := m.lastTONRefund(ctx, payment, true)
		if e != nil {
			return e
		}
		if r.Id != refund {
			return apperror.New(apperror.Conflict, nil)
		}
		var q model.MerchantTonRefundFee
		e = tx.QueryRowCtx(ctx, &q, "SELECT * FROM merchant_ton_refund_fee WHERE id=? AND refund_id=? FOR UPDATE", id, refund)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return e
		}
		rate, e := decimal.NewFromString(r.UsdPerTon)
		if e != nil {
			return e
		}
		if in != tonConsent(q, rate, in.PaymentIdx, in.RefundIdx, q.BodyHash, in.QuoteIdx, r.PrincipalUsdtAtoms > 0) {
			return apperror.New(apperror.Conflict, nil)
		}
		if q.AuthorizedAt.Valid {
			return nil
		}
		if !canIncreaseTONFee(r) || q.BodyHash != r.BodyHash || q.PreviousNano != r.FeeCapNano || q.PreviousFundingNano != r.FundingCapNano || !q.CapUsd.Equal(tonRefundFeeUSD(q.CapNano, q.FundingCapNano, rate)) {
			return apperror.New(apperror.Conflict, nil)
		}
		if _, e = m.verifyTONSource(ctx, s.codecs[OrderRealm], order, r); e != nil {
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
		res, e := tx.ExecCtx(ctx, "UPDATE merchant_ton_refund_fee SET authorized_by=?,authorized_at=UTC_TIMESTAMP(6) WHERE id=? AND authorized_at IS NULL AND expires_at>UTC_TIMESTAMP(6)", actor.ID, id)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return apperror.New(apperror.Conflict, nil)
		}
		next := r.State
		if next == TONRefundExhausted {
			next = TONRefundRetryReady
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_ton_refund SET fee_cap_nano=?,funding_cap_nano=?,fee_cap_usd=?,state=? WHERE id=?", q.CapNano, q.FundingCapNano, q.CapUsd, next, r.Id); e != nil {
			return e
		}
		return s.audit(ctx, m, actor, actionIncreaseTONRefund, TONRefundRealm, &Account{Id: r.Id}, r.State, next, in.QuoteIdx, ResultSuccess)
	})
	return
}
