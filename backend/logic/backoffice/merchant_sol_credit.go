package backoffice

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	actionCreditMerchantSol = "credit_merchant_sol"
	MerchantCreditReady     = "ready"
	MerchantCreditBlocked   = "blocked"
	MerchantCreditDisabled  = "disabled"
)

type MerchantSolCreditRequest struct {
	OrderIdx, QuoteIdx, MerchantIdx, UserIdx string
	AmountUSD, BalanceUSD, Signature, Reason string
	Revision                                 int64
}

type MerchantSolCreditResult struct {
	OrderIdx, MerchantIdx, AmountUSD, VoucherIdx string
	CreditedAt                                   int64
}

func (s *Service) inspectMerchantSolCredit(ctx context.Context, r *PaymentReview, id int64, idx string) error {
	r.SolCreditState = MerchantCreditBlocked
	m, err := deposit.MerchantSolCredit(ctx, s.store.conn, r.QuoteIdx, idx, false)
	if errors.Is(err, deposit.ErrMerchantSolEvidence) {
		logx.WithContext(ctx).Errorw("merchant credit evidence rejected", logx.Field("orderIdx", idx), logx.Field("quoteIdx", r.QuoteIdx), logx.Field("cause", err))
		return nil
	}
	if err != nil {
		return err
	}
	// The worker can finish while the read-only detail is being assembled.
	if m.Source.CreditVoucherId.Valid {
		return apperror.New(apperror.NotFound, nil)
	}
	if m.Order.ID != id || m.Order.Merchant != r.MerchantID || m.Order.Payer != r.UserID || !m.Order.Amount.Equal(r.Amount) ||
		m.Source.TxSignature.String != r.Signature || m.Source.Snapshot != r.Snapshot ||
		r.Balance.Valid != (m.Quote.CombinedBalanceUSD != "") || r.Balance.Valid && r.Balance.Decimal.StringFixed(2) != m.Quote.CombinedBalanceUSD {
		return nil
	}
	r.ChainUSD = m.Quote.TargetUSD
	r.FinalizedSlot = m.Source.FinalizedSlot
	r.NetworkFeeSol = decimal.New(m.Source.ActualLamportsFee, -9).String()
	r.SolCreditState = MerchantCreditDisabled
	if s.localPaymentsEnabled {
		r.SolCreditState = MerchantCreditReady
	}
	return nil
}

// An operator confirms a particular checkout and its displayed split. All
// posting amounts and accounts are derived again from the locked payment.
func (s *Service) CreditMerchantSol(ctx context.Context, actor Actor, in MerchantSolCreditRequest) (MerchantSolCreditResult, error) {
	var out MerchantSolCreditResult
	if actor.Realm != Admin || !s.localPaymentsEnabled {
		return out, apperror.New(apperror.PermissionDenied, nil)
	}
	id, err := s.Decode(OrderRealm, in.OrderIdx)
	in.Reason = strings.TrimSpace(in.Reason)
	if err != nil || id <= 0 || !orderToken.MatchString(in.QuoteIdx) || in.MerchantIdx == "" || in.UserIdx == "" || in.AmountUSD == "" ||
		in.Signature == "" || len(in.Signature) > 88 || in.Revision < 0 || !reasonOK(in.Reason) {
		return out, apperror.New(apperror.InvalidArgument, err)
	}
	target := &Account{Id: id}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		store := s.store.session(tx)
		if _, e := s.check(ctx, store, actor, true, true); e != nil {
			return e
		}
		m, e := deposit.MerchantSolCredit(ctx, tx, in.QuoteIdx, in.OrderIdx, true)
		if errors.Is(e, deposit.ErrMerchantSolEvidence) {
			return apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return e
		}
		merchant, e := s.Idx(MerchantProfile, m.Order.Merchant)
		if e != nil {
			return e
		}
		user, e := s.Idx(Product, m.Order.Payer)
		if e != nil {
			return e
		}
		if m.Order.ID != id || merchant != in.MerchantIdx || user != in.UserIdx || m.Source.TxSignature.String != in.Signature ||
			m.Order.Amount.StringFixed(2) != in.AmountUSD || m.Quote.CombinedBalanceUSD != in.BalanceUSD {
			return apperror.New(apperror.Conflict, deposit.ErrMerchantSolEvidence)
		}
		rev, e := evidenceRevision(ctx, tx, paymentreview.Payment, m.Source.Id, in.Signature)
		if e != nil {
			return e
		}
		if rev != in.Revision {
			return apperror.New(apperror.Conflict, paymentreview.ErrRevision)
		}
		row := &m.Source.SolDepositOrder
		replay := row.CreditVoucherId.Valid
		if !replay {
			if e = m.Post(ctx, s.accounts); e != nil {
				return e
			}
			row, e = model.NewSolDepositOrderModel(sqlx.NewSqlConnFromSession(tx)).FindOne(ctx, row.Id)
			if e != nil {
				return e
			}
		}
		voucher, e := s.Idx(VoucherRealm, row.CreditVoucherId.Int64)
		if e != nil {
			return e
		}
		out = MerchantSolCreditResult{OrderIdx: in.OrderIdx, MerchantIdx: merchant, AmountUSD: row.CreditedUsd.Decimal.StringFixed(2), VoucherIdx: voucher, CreditedAt: row.CreditedAt.Time.UnixMilli()}
		if replay {
			return nil
		}
		before := fmt.Sprintf("%s %s slot %d v%d", in.QuoteIdx, in.Signature, row.FinalizedSlot, rev)
		after := fmt.Sprintf("merchant %s USD %s chain %s voucher %s", merchant, out.AmountUSD, m.Quote.TargetUSD, voucher)
		return s.audit(ctx, store, actor, actionCreditMerchantSol, OrderRealm, target, before, after, in.Reason, ResultSuccess)
	})
	if err != nil {
		return MerchantSolCreditResult{}, s.failure(ctx, actor, actionCreditMerchantSol, OrderRealm, target, in.Reason, err)
	}
	return out, nil
}
