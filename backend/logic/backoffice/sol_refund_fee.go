package backoffice

import (
	"context"
	"errors"
	"math"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolRefundFeeRealm     Realm = "sol_refund_fee"
	actionAuthorizeSolFee       = "authorize_sol_refund_fee"
)

type SolRefundFeeConsent struct {
	AddedFundingSOL, AddedFundingUSD, FundingCapSOL, FundingCapUSD string
	QuoteIdx, RefundIdx, PayoutSignature, RefundUSDPerSOL          string
	AddedSOL, AddedUSD, FeeCapSOL, FeeCapUSD                       string
}

type SolRefundFeePreview struct {
	SolRefundFeeConsent
	RemainingSOL, RetryFeeSOL, AvailableUSD, ShortfallUSD string
	ExpiresAt                                             int64
}

func feeConsent(q model.MerchantSolRefundFee, quote, refund, signature string) SolRefundFeeConsent {
	v := SolRefundFeeConsent{
		QuoteIdx: quote, RefundIdx: refund, PayoutSignature: signature, RefundUSDPerSOL: q.UsdPerSol,
		AddedSOL: decimal.New(q.CapLamports-q.PreviousLamports, -9).String(), AddedUSD: q.CapUsd.Sub(q.PreviousUsd).StringFixed(2),
		FeeCapSOL: decimal.New(q.CapLamports, -9).String(), FeeCapUSD: q.CapUsd.StringFixed(2),
	}
	if q.FundingCap > q.PreviousFunding {
		v.AddedFundingSOL = decimal.New(q.FundingCap-q.PreviousFunding, -9).String()
		v.AddedFundingUSD = q.FundingCapUsd.Sub(q.PreviousFundingUsd).StringFixed(2)
		v.FundingCapSOL = decimal.New(q.FundingCap, -9).String()
		v.FundingCapUSD = q.FundingCapUsd.StringFixed(2)
	}
	return v
}

func additionalReserve(q model.MerchantSolRefundFee) decimal.Decimal {
	return q.CapUsd.Sub(q.PreviousUsd).Add(q.FundingCapUsd.Sub(q.PreviousFundingUsd))
}

// Only an already approved refund with a proven nonpayment can be retried.
// Reauthorization does not approve a new refund or permit a new recipient.
func canIncreaseSolFee(r model.MerchantSolRefund) bool {
	return (r.State == SolRefundExhausted || r.State == SolRefundRetryReady) && r.PayoutId.Valid && r.MerchantLamports <= r.FeeCapLamports
}

func (s *Service) PreviewSolRefundFee(ctx context.Context, chain *chainassets.Service, no string) (SolRefundFeePreview, error) {
	var empty SolRefundFeePreview
	if !s.RefundsEnabled() {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if !orderNumber.MatchString(no) {
		return empty, apperror.New(apperror.InvalidArgument, nil)
	}
	p, a, err := s.orderOwner(ctx, s.store, false)
	if err != nil {
		return empty, err
	}
	if a.Realm != Merchant || (p.State != Active && p.State != Paused) {
		return empty, apperror.New(apperror.PermissionDenied, nil)
	}
	order, err := s.store.order(ctx, p.MerchantID, no)
	if err != nil {
		return empty, err
	}
	r, err := s.LatestSolRefund(ctx, order.Id)
	if err != nil {
		return empty, err
	}
	if !canIncreaseSolFee(r) {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	if err = s.verifySolRefund(ctx, s.store, order, r); err != nil {
		return empty, err
	}
	idx, err := s.Idx(SolRefundRealm, r.Id)
	if err != nil {
		return empty, err
	}
	plan, expiry, err := chain.MerchantSolanaRetry(ctx, p.MerchantID, refundAsset(r), r.Sender, r.Recipient, refundAtoms(r))
	if err != nil {
		return empty, err
	}
	fee := plan.Fee
	if fee > math.MaxInt64-r.MerchantLamports {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("refund fee overflow"))
	}
	rate, err := decimal.NewFromString(r.UsdPerSol)
	if err != nil {
		return empty, err
	}
	// Reuse the unspent amount. Round the combined cap once, never each increase.
	cap := max(r.FeeCapLamports, r.MerchantLamports+fee)
	funding := max(plan.Funding, r.FundingCapLamports)
	q := model.MerchantSolRefundFee{
		PreviousFunding: r.FundingCapLamports, PreviousFundingUsd: r.FundingCapUsd, FundingCap: funding, FundingCapUsd: decimal.New(funding, -9).Mul(rate).Truncate(2),
		RefundId: r.Id, PayoutId: r.PayoutId.Int64, MerchantLamports: r.MerchantLamports,
		PreviousLamports: r.FeeCapLamports, CapLamports: cap, UsdPerSol: r.UsdPerSol,
		PreviousUsd: r.FeeCapUsd, CapUsd: decimal.New(cap, -9).Mul(rate).Truncate(2), ExpiresAt: expiry,
	}
	var funds struct {
		Available decimal.Decimal `db:"available"`
	}
	if err = s.store.conn.QueryRowCtx(ctx, &funds, "SELECT balance_usd-refund_held_usd AS available FROM merchant_payable WHERE merchant_id=?", p.MerchantID); err != nil {
		return empty, err
	}
	short := decimal.Max(decimal.Zero, additionalReserve(q).Sub(funds.Available))
	var quote string
	if (cap > r.FeeCapLamports || funding > r.FundingCapLamports) && short.IsZero() {
		res, e := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_sol_refund_fee
 (refund_id,payout_id,merchant_lamports,previous_lamports,cap_lamports,usd_per_sol,previous_usd,cap_usd,expires_at,previous_funding,previous_funding_usd,funding_cap,funding_cap_usd)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.Id, q.PayoutId, q.MerchantLamports, q.PreviousLamports, cap, q.UsdPerSol, q.PreviousUsd, q.CapUsd, expiry, q.PreviousFunding, q.PreviousFundingUsd, q.FundingCap, q.FundingCapUsd)
		if e != nil {
			return empty, e
		}
		id, e := res.LastInsertId()
		if e != nil {
			return empty, e
		}
		quote, err = s.Idx(SolRefundFeeRealm, id)
		if err != nil {
			return empty, err
		}
	}
	return SolRefundFeePreview{
		SolRefundFeeConsent: feeConsent(q, quote, idx, r.PayoutSignature), RemainingSOL: decimal.New(r.FeeCapLamports-r.MerchantLamports, -9).String(),
		RetryFeeSOL: decimal.New(fee, -9).String(), AvailableUSD: funds.Available.StringFixed(2), ShortfallUSD: short.StringFixed(2), ExpiresAt: expiry.UnixMilli(),
	}, nil
}

// The order lock serializes consent with signing. A repeated consent returns
// the current order even if its replacement payout has since settled.
func (s *Service) AuthorizeSolRefundFee(ctx context.Context, no string, in SolRefundFeeConsent) (order model.MerchantOrder, err error) {
	if !s.RefundsEnabled() {
		return order, apperror.New(apperror.ServiceUnavailable, nil)
	}
	id, err := s.Decode(SolRefundFeeRealm, in.QuoteIdx)
	if err != nil || !orderNumber.MatchString(no) {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	refundID, err := s.Decode(SolRefundRealm, in.RefundIdx)
	if err != nil {
		return order, apperror.New(apperror.InvalidArgument, err)
	}
	var actor Actor
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		p, a, e := s.orderOwner(ctx, m, true)
		actor = a
		if e != nil {
			return e
		}
		if a.Realm != Merchant || (p.State != Active && p.State != Paused) {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		e = tx.QueryRowCtx(ctx, &order, orderSelect+" WHERE merchant_id=? AND order_no=? FOR UPDATE", p.MerchantID, no)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, nil)
		}
		if e != nil {
			return e
		}
		r, e := m.lastSolRefund(ctx, order.Id, true)
		if e != nil {
			return e
		}
		if r.Id != refundID {
			return apperror.New(apperror.Conflict, nil)
		}
		var row struct {
			model.MerchantSolRefundFee
			Signature string `db:"signature"`
		}
		e = tx.QueryRowCtx(ctx, &row, `SELECT f.*,p.signature FROM merchant_sol_refund_fee f
 JOIN solana_payout p ON p.id=f.payout_id WHERE f.id=? AND f.refund_id=? FOR UPDATE`, id, r.Id)
		if errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.Conflict, nil)
		}
		if e != nil {
			return e
		}
		q := row.MerchantSolRefundFee
		if in != feeConsent(q, in.QuoteIdx, in.RefundIdx, row.Signature) {
			return apperror.New(apperror.Conflict, nil)
		}
		if q.AuthorizedAt.Valid {
			return nil
		}
		if !canIncreaseSolFee(r) || q.PayoutId != r.PayoutId.Int64 || in.PayoutSignature != r.PayoutSignature ||
			q.PreviousFunding != r.FundingCapLamports || !q.PreviousFundingUsd.Equal(r.FundingCapUsd) ||
			q.MerchantLamports != r.MerchantLamports || q.PreviousLamports != r.FeeCapLamports || !q.PreviousUsd.Equal(r.FeeCapUsd) || q.UsdPerSol != r.UsdPerSol {
			return apperror.New(apperror.Conflict, errors.New("stale SOL refund fee quote"))
		}
		if e = s.verifySolRefund(ctx, m, order, r); e != nil {
			return e
		}
		rate, e := decimal.NewFromString(q.UsdPerSol)
		if e != nil || !decimal.New(q.CapLamports, -9).Mul(rate).Truncate(2).Equal(q.CapUsd) || !decimal.New(q.FundingCap, -9).Mul(rate).Truncate(2).Equal(q.FundingCapUsd) {
			return apperror.New(apperror.Conflict, errors.New("refund fee cap differs from quote rate"))
		}
		if e = reserveSolFee(ctx, tx, p.MerchantID, refundHold(r), additionalReserve(q)); e != nil {
			return e
		}
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_sol_refund_fee SET authorized_at=UTC_TIMESTAMP(6),authorized_by=?
 WHERE id=? AND authorized_at IS NULL AND expires_at>UTC_TIMESTAMP(6)`, a.ID, id)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil {
			return e
		} else if n != 1 {
			return apperror.New(apperror.Conflict, errors.New("expired SOL refund fee quote"))
		}
		_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_refund SET state=?,fee_cap_lamports=?,fee_cap_usd=?,funding_cap_lamports=?,funding_cap_usd=? WHERE id=?", SolRefundRetryReady, q.CapLamports, q.CapUsd, q.FundingCap, q.FundingCapUsd, r.Id)
		if e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionAuthorizeSolFee, SolRefundRealm, &Account{Id: r.Id}, decimal.New(q.PreviousLamports, -9).String(), in.FeeCapSOL, in.QuoteIdx, ResultSuccess)
	})
	if err != nil && actor.Realm == Merchant && actor.ID > 0 {
		err = s.failure(ctx, actor, actionAuthorizeSolFee, SolRefundRealm, &Account{Id: refundID}, in.QuoteIdx, err)
	}
	return
}

func reserveSolFee(ctx context.Context, tx sqlx.Session, merchantID int64, previous, extra decimal.Decimal) error {
	var funds struct {
		Held      decimal.Decimal `db:"refund_held_usd"`
		Available decimal.Decimal `db:"available"`
	}
	if err := tx.QueryRowCtx(ctx, &funds, "SELECT refund_held_usd,balance_usd-refund_held_usd AS available FROM merchant_payable WHERE merchant_id=? FOR UPDATE", merchantID); err != nil {
		return err
	}
	if funds.Held.LessThan(previous) {
		return errors.New("missing merchant SOL refund reservation")
	}
	if funds.Available.LessThan(extra) {
		return apperror.New(apperror.InsufficientBalance, nil)
	}
	if extra.IsZero() {
		return nil
	}
	_, err := tx.ExecCtx(ctx, "UPDATE merchant_payable SET refund_held_usd=refund_held_usd+? WHERE merchant_id=?", extra, merchantID)
	return err
}
