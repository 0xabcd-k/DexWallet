package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolSettlementQuoteRealm Realm = "settlement_quote"
	SolSettlementGasPolicy        = "sol_actual_shared_v1"
	SettlementApproved            = "approved"
	SettlementRequested           = "requested"
	actionConfirmSettlement       = "confirm_sol_settlement"
	actionApproveSettlement       = "approve_sol_settlement"
	actionRequestSolPayout        = "request_sol_payout"
)

// Keep the original application unchanged. A draft never changes the price
// visible to either party until the merchant accepts it in the hold transaction.
const settlementSelect = `SELECT s.id,s.merchant_id,s.address_version,s.network,s.asset_id,s.recipient,s.sender,s.amount_usd,
 COALESCE(q.usd_per_sol,s.usd_per_sol) usd_per_sol,COALESCE(q.rate_source,s.rate_source) rate_source,
 COALESCE(q.rate_version,s.rate_version) rate_version,COALESCE(q.net_lamports,s.net_lamports) net_lamports,
 COALESCE(q.fee_cap_lamports,s.fee_cap_lamports) fee_cap_lamports,COALESCE(q.expires_at,s.expires_at) expires_at,
 s.payout_id,s.payout_signature,s.used_fee_lamports,s.network_fee_lamports,s.charged_usd,s.closed_at,
 s.state,s.submitted_at,s.reviewed_at,s.review_reason,s.accepted_quote_id,s.requested_at,s.request_fee_lamports
 FROM merchant_sol_settlement s LEFT JOIN merchant_sol_settlement_quote q ON q.id=s.accepted_quote_id`

type SettlementReview struct {
	QuoteIdx, ExpectedState, PayoutSignature, Reason string
}

func (s *Service) SettlementReviewEnabled() bool { return s.settlementReview }

func (s *Service) auditSettlement(ctx context.Context, m *store, a Actor, action string, before, after SolSettlement, reason string) error {
	describe := func(r SolSettlement) (string, error) {
		if !r.AcceptedQuoteId.Valid {
			return r.State, nil
		}
		idx, err := s.Idx(SolSettlementQuoteRealm, r.AcceptedQuoteId.Int64)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s quote=%s", r.State, idx), nil
	}
	previous, err := describe(before)
	if err != nil {
		return err
	}
	current, err := describe(after)
	if err != nil {
		return err
	}
	return s.audit(ctx, m, a, action, SolSettlementRealm, &Account{Id: after.Id}, previous, current, reason, ResultSuccess)
}

func (s *Service) matchesSettlementQuote(r SolSettlement, idx string) bool {
	if !r.AcceptedQuoteId.Valid {
		return idx == ""
	}
	id, err := s.Decode(SolSettlementQuoteRealm, idx)
	return err == nil && id == r.AcceptedQuoteId.Int64
}

func settlementQuote(r SolSettlement) model.MerchantSolSettlementQuote {
	return model.MerchantSolSettlementQuote{SettlementId: r.Id, PreviousId: r.AcceptedQuoteId.Int64, PreviousPayoutId: r.PayoutId.Int64,
		UsdPerSol: r.UsdPerSol, RateSource: r.RateSource, RateVersion: r.RateVersion,
		NetLamports: r.NetLamports, FeeCapLamports: r.FeeCapLamports, ExpiresAt: r.ExpiresAt, FeePolicy: SolSettlementGasPolicy}
}

func (m *store) saveSettlementQuote(ctx context.Context, q *model.MerchantSolSettlementQuote) error {
	result, err := model.NewMerchantSolSettlementQuoteModel(m.conn).Insert(ctx, q)
	if err != nil {
		return err
	}
	q.Id, err = result.LastInsertId()
	return err
}

func (s *Service) readSolSettlement(ctx context.Context, idx string) (r SolSettlement, err error) {
	id, err := s.Decode(SolSettlementRealm, idx)
	if err != nil {
		return r, apperror.New(apperror.InvalidArgument, err)
	}
	err = s.store.conn.QueryRowCtx(ctx, &r, settlementSelect+" WHERE s.id=? AND s.submitted_at IS NOT NULL", id)
	if errors.Is(err, sqlx.ErrNotFound) {
		return r, apperror.New(apperror.NotFound, err)
	}
	return r, err
}

func (s *Service) settlementRoute(r SolSettlement) bool {
	return s.settlementReview && r.Sender == s.settlementTreasury && r.AssetId == chainassets.SolanaDevnetSOL && r.Network == chainassets.SolanaDevnet
}

func canReviseSettlement(r SolSettlement, now time.Time) bool {
	// Once manually requested, an unexpired execution must not be displaced.
	return r.State == SettlementPending || r.State == SettlementApproved || r.State == SettlementRetryReady || r.State == SettlementRequested && !now.Before(r.ExpiresAt)
}

// Repricing spends no new availability. It binds the existing hold and original
// recipient, even when another address has since become the default.
func (s *Service) RequoteSolSettlement(ctx context.Context, a Actor, chain SolSettlementQuoter, idx, previous string) (SolSettlement, error) {
	var empty SolSettlement
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return empty, err
	}
	r, err := s.readSolSettlement(ctx, idx)
	if err != nil {
		return empty, err
	}
	if r.MerchantId != p.MerchantID {
		return empty, apperror.New(apperror.NotFound, nil)
	}
	if !s.settlementRoute(r) || p.State != Active {
		return empty, apperror.New(apperror.PermissionDenied, nil)
	}
	if !s.matchesSettlementQuote(r, previous) || !canReviseSettlement(r, time.Now()) {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	if err = priceSolSettlement(ctx, chain, &r); err != nil {
		return empty, err
	}
	q := settlementQuote(r)
	if err = s.store.saveSettlementQuote(ctx, &q); err != nil {
		return empty, err
	}
	// This value is a preview only. The accepted pointer in storage is unchanged.
	r.AcceptedQuoteId = sql.NullInt64{Int64: q.Id, Valid: true}
	r.State = SettlementQuoted
	r.ReviewReason = ""
	r.RequestedAt = sql.NullTime{}
	r.RequestFeeLamports = 0
	r.UsedFeeLamports, r.PayoutSignature, r.PayoutId = 0, "", sql.NullInt64{}
	return r, nil
}

// Serialize with the merchant's other reservations. Check the historical
// address row, never the latest default, as well as the outstanding hold.
func (m *store) verifySettlementHold(ctx context.Context, r SolSettlement) error {
	target, err := m.addressVersion(ctx, r.MerchantId, r.AddressVersion, true)
	if err != nil {
		return err
	}
	if target.State != AddressApproved || target.Network != r.Network || target.AssetId != r.AssetId || target.Address != r.Recipient {
		return apperror.New(apperror.Conflict, errors.New("original settlement destination differs"))
	}
	var reserved bool
	if err = m.conn.QueryRowCtx(ctx, &reserved, "SELECT settlement_held_usd>=? FROM merchant_payable WHERE merchant_id=? FOR UPDATE", settlementRemaining(r), r.MerchantId); err != nil {
		return err
	}
	if !reserved {
		return apperror.New(apperror.Conflict, errors.New("missing merchant settlement hold"))
	}
	return nil
}

func (s *Service) ConfirmSolSettlement(ctx context.Context, a Actor, idx, quoteIdx, policy string) (r SolSettlement, err error) {
	id, e := s.Decode(SolSettlementRealm, idx)
	if e != nil {
		return r, apperror.New(apperror.InvalidArgument, e)
	}
	qid, e := s.Decode(SolSettlementQuoteRealm, quoteIdx)
	if e != nil || policy != SolSettlementGasPolicy {
		return r, apperror.New(apperror.InvalidArgument, e)
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if e := s.merchantAccess(ctx, m, a, true); e != nil {
			return e
		}
		p, e := m.onboarding(ctx, a.ID, true)
		if e != nil {
			return e
		}
		r, e = m.lockSolSettlement(ctx, id)
		if e != nil {
			return e
		}
		if p.MerchantID != r.MerchantId {
			return apperror.New(apperror.NotFound, nil)
		}
		if r.AcceptedQuoteId.Int64 == qid {
			return nil
		}
		if !s.settlementRoute(r) || p.State != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		var q model.MerchantSolSettlementQuote
		if e = m.conn.QueryRowCtx(ctx, &q, "SELECT * FROM merchant_sol_settlement_quote WHERE id=? AND settlement_id=? FOR UPDATE", qid, id); errors.Is(e, sqlx.ErrNotFound) {
			return apperror.New(apperror.NotFound, e)
		} else if e != nil {
			return e
		}
		if q.AcceptedAt.Valid || q.FeePolicy != policy || q.PreviousId != r.AcceptedQuoteId.Int64 || q.PreviousPayoutId != r.PayoutId.Int64 {
			return apperror.New(apperror.Conflict, nil)
		}
		if e = m.verifySettlementHold(ctx, r); e != nil {
			return e
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		if !canReviseSettlement(r, now) || !now.Before(q.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		before := r
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement_quote SET accepted_at=? WHERE id=?", now, qid); e != nil {
			return e
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET accepted_quote_id=?,state=?,reviewed_at=NULL,
    review_reason='',requested_at=NULL,request_fee_lamports=0,payout_id=NULL,payout_signature='',used_fee_lamports=0 WHERE id=?`, qid, SettlementPending, id); e != nil {
			return e
		}
		r, e = m.lockSolSettlement(ctx, id)
		if e != nil {
			return e
		}
		return s.auditSettlement(ctx, m, a, actionConfirmSettlement, before, r, "")
	})
	if err != nil {
		err = s.failure(ctx, a, actionConfirmSettlement, SolSettlementRealm, &Account{Id: id}, "", err)
	}
	return r, err
}

func priceSolSettlement(ctx context.Context, chain SolSettlementQuoter, r *SolSettlement) error {
	terms, err := chain.QuoteSolWithdrawal(ctx, -r.MerchantId, r.Sender, r.Recipient, settlementRemaining(*r))
	if err != nil {
		return err
	}
	if !terms.Rate.IsPositive() || !terms.FeeAtoms.IsPositive() || !terms.NetAtoms.IsPositive() ||
		!terms.NetAtoms.IsInteger() || !terms.FeeAtoms.IsInteger() || !terms.NetAtoms.BigInt().IsInt64() || !terms.FeeAtoms.BigInt().IsInt64() {
		return apperror.New(apperror.ServiceUnavailable, errors.New("invalid SOL settlement terms"))
	}
	if !withinSettlementAmount(settlementRemaining(*r), terms.Rate, terms.NetAtoms, terms.FeeAtoms) {
		return apperror.New(apperror.Conflict, errors.New("settlement quantity differs from USD total"))
	}
	r.UsdPerSol, r.RateVersion, r.RateSource = terms.Rate.String(), terms.RateVersion, terms.RateSource
	r.NetLamports, r.FeeCapLamports, r.ExpiresAt = terms.NetAtoms.IntPart(), terms.FeeAtoms.IntPart(), terms.ExpiresAt
	return nil
}

func settlementRemaining(r SolSettlement) decimal.Decimal { return r.AmountUsd.Sub(r.ChargedUsd) }

func withinSettlementAmount(amount, rate, net, fee decimal.Decimal) bool {
	gross, _ := amount.Shift(9).QuoRem(rate, 0)
	return gross.Equal(net.Add(fee))
}
