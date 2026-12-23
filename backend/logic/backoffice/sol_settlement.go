package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolSettlementRealm     Realm = "sol_settlement"
	SettlementQuoted             = "quoted"
	SettlementPending            = "pending"
	SettlementRejected           = "rejected"
	actionApplySettlement        = "apply_sol_settlement"
	actionRejectSettlement       = "reject_sol_settlement"
)

type SolSettlement = model.MerchantSolSettlement

type SolSettlementQuoter interface {
	PreviewTONUSDTSettlement(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error)
	PreviewTONWithdrawal(context.Context, int64, chainassets.TONWithdrawalConfig, string, string, decimal.Decimal) (chainassets.TONWithdrawalPreview, error)
	QuoteNileUSDTWithdrawal(context.Context, int64, string, string, decimal.Decimal, int64) (chainassets.WithdrawalTerms, error)
	QuoteWithdrawal(context.Context, int64, string, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error)
}

// A quote has no spending authority. Only the server chooses the merchant,
// approved destination and treasury. Never hold database locks across RPCs.
func (s *Service) QuoteSolSettlement(ctx context.Context, a Actor, chain SolSettlementQuoter, version int64, raw string) (row SolSettlement, err error) {
	return s.QuoteSettlement(ctx, a, chain, version, raw, "")
}

func (s *Service) QuoteSettlement(ctx context.Context, a Actor, chain SolSettlementQuoter, version int64, raw, tonPublicKey string) (row SolSettlement, err error) {
	amount, err := transfer.ParseAmount(raw)
	if err != nil || version < 1 || amount.LessThan(decimal.NewFromInt(devnetSettlementMinimumUSD)) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	v, err := s.OwnMerchantFunds(ctx, a)
	if err != nil {
		return row, err
	}
	if !v.CanQuote {
		return row, apperror.New(apperror.PermissionDenied, nil)
	}
	if version != v.Address.Version {
		return row, apperror.New(apperror.Conflict, nil)
	}
	if amount.GreaterThan(v.Available) {
		return row, apperror.New(apperror.InsufficientBalance, nil)
	}
	if tonPublicKey != "" && !chainassets.IsTONWithdrawalAsset(v.Address.AssetId) {
		return row, apperror.New(apperror.InvalidArgument, nil)
	}
	row = SolSettlement{TonPublicKey: tonPublicKey, MerchantId: v.MerchantID, AddressVersion: version, Network: v.Address.Network, AssetId: v.Address.AssetId,
		Recipient: v.Address.Address, Sender: s.settlementSender(v.Address.AssetId), AmountUsd: amount, State: SettlementQuoted}
	if err = s.priceSolSettlement(ctx, chain, &row); err != nil {
		return row, err
	}
	if !v.CanApply {
		return row, nil
	}
	res, err := model.NewMerchantSolSettlementModel(s.store.conn).Insert(ctx, &row)
	if err != nil {
		return row, err
	}
	row.Id, err = res.LastInsertId()
	return row, err
}

func (m *store) lockSolSettlement(ctx context.Context, id int64) (row SolSettlement, err error) {
	err = m.conn.QueryRowCtx(ctx, &row, settlementSelect+" WHERE s.id=? FOR UPDATE", id)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = apperror.New(apperror.NotFound, err)
	}
	return row, err
}

func (s *Service) ApplySolSettlement(ctx context.Context, a Actor, idx string, consent SettlementConsent) (row SolSettlement, err error) {
	id, err := s.Decode(SolSettlementRealm, idx)
	if err != nil {
		return row, apperror.New(apperror.InvalidArgument, err)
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
		row, e = m.lockSolSettlement(ctx, id)
		if e != nil {
			return e
		}
		if p.MerchantID != row.MerchantId {
			return apperror.New(apperror.NotFound, nil)
		}
		// A retry after an unknown commit must return the original application,
		// even after a price expiry, a treasury rotation or a rejection.
		if row.SubmittedAt.Valid {
			return nil
		}
		enabled := s.settlementApplications
		if row.AssetId != chainassets.SolanaDevnetSOL {
			enabled = s.settlementRoute(row)
		}
		if !enabled || p.State != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		target, e := m.currentSettlementAddress(ctx, p.MerchantID, true)
		if e != nil {
			return e
		}
		if target.Version != row.AddressVersion || target.Network != row.Network || target.AssetId != row.AssetId || target.Address != row.Recipient || row.Sender != s.settlementSender(row.AssetId) || row.State != SettlementQuoted {
			return apperror.New(apperror.Conflict, errors.New("settlement target or terms changed"))
		}
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET settlement_held_usd=settlement_held_usd+?
    WHERE merchant_id=? AND `+availablePayableSQL+`>=?`, row.AmountUsd, row.MerchantId, row.AmountUsd)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
		// Recheck the deadline after waiting for the payable lock. Expiry rolls back the hold.
		now := time.Now().UTC().Truncate(time.Millisecond)
		if !now.Before(row.ExpiresAt) {
			return apperror.New(apperror.Conflict, errors.New("settlement quote expired"))
		}
		before := row
		row.State, row.SubmittedAt = SettlementPending, sql.NullTime{Time: now, Valid: true}
		// Legacy clients may still reserve funds. They cannot authorize a payout implicitly.
		if consent != (SettlementConsent{}) || row.AssetId != chainassets.SolanaDevnetSOL {
			if !s.settlementRoute(row) || !consent.matches(row.AssetId, row.FundingCapLamports, row.EstimatedFundingNano) {
				return apperror.New(apperror.Conflict, nil)
			}
			quote := settlementQuote(row)
			quote.AcceptedAt = row.SubmittedAt
			if e = m.saveSettlementQuote(ctx, &quote); e != nil {
				return e
			}
			row.AcceptedQuoteId = sql.NullInt64{Int64: quote.Id, Valid: true}
		}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,submitted_at=?,accepted_quote_id=? WHERE id=?", row.State, now, row.AcceptedQuoteId, id); e != nil {
			return e
		}
		return s.auditSettlement(ctx, m, a, actionApplySettlement, before, row, "")
	})
	if err != nil {
		err = s.failure(ctx, a, actionApplySettlement, SolSettlementRealm, &Account{Id: id}, "", err)
	}
	return row, err
}

// An application switch must not block release of an unexecuted hold.
// "requested" is strictly unsigned and unexported. A signer must move out
// of this state under the same row lock before releasing any executable data.
func (s *Service) RejectSolSettlement(ctx context.Context, a Actor, idx string, decision SettlementReview) (row SolSettlement, err error) {
	reason := decision.Reason
	if decision.ExpectedState == "" {
		decision.ExpectedState = SettlementPending
	}
	id, err := s.Decode(SolSettlementRealm, idx)
	if err != nil || !reasonOK(reason) {
		return row, apperror.New(apperror.InvalidArgument, err)
	}
	if !s.localPaymentsEnabled {
		return row, apperror.New(apperror.PermissionDenied, nil)
	}
	reason = strings.TrimSpace(reason)
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		var e error
		row, e = m.lockSolSettlement(ctx, id)
		if e != nil {
			return e
		}
		if !s.matchesSettlementQuote(row, decision.QuoteIdx) || row.PayoutSignature != decision.PayoutSignature {
			return apperror.New(apperror.Conflict, nil)
		}
		if (row.State == SettlementRejected || row.State == SettlementFailed && decision.ExpectedState == SettlementRetryReady) && row.ReviewReason == reason {
			return nil
		}
		// Retry-ready has no executable transfer left. The exact last signature
		// prevents a stale review from releasing a replacement's reservation.
		stop := row.State == SettlementRetryReady
		if row.State != decision.ExpectedState || !canReviseSettlement(row, time.Now()) {
			return apperror.New(apperror.Conflict, nil)
		}
		before := row
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET settlement_held_usd=settlement_held_usd-?
    WHERE merchant_id=? AND settlement_held_usd>=?`, settlementRemaining(row), row.MerchantId, settlementRemaining(row))
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return apperror.New(apperror.Conflict, errors.New("missing merchant settlement hold"))
		}
		row.ReviewReason = reason
		row.ReviewedAt = sql.NullTime{Time: time.Now().UTC().Truncate(time.Millisecond), Valid: true}
		if stop {
			row.State, row.ClosedAt = SettlementFailed, row.ReviewedAt
		} else {
			row.State = SettlementRejected
			row.RequestedAt, row.RequestFeeLamports, row.RequestFeeWei, row.RequestFeeSun, row.RequestFeeNano = sql.NullTime{}, 0, decimal.Zero, 0, 0
		}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,review_reason=?,reviewed_at=?,requested_at=?,request_fee_lamports=?,request_fee_wei=?,request_fee_sun=?,request_fee_nano=?,closed_at=? WHERE id=?`, row.State, reason, row.ReviewedAt, row.RequestedAt, row.RequestFeeLamports, row.RequestFeeWei, row.RequestFeeSun, row.RequestFeeNano, row.ClosedAt, id); e != nil {
			return e
		}
		return s.auditSettlement(ctx, m, a, actionRejectSettlement, before, row, reason)
	})
	if err != nil {
		err = s.failure(ctx, a, actionRejectSettlement, SolSettlementRealm, &Account{Id: id}, reason, err)
	}
	return row, err
}

func (s *Service) OwnSolSettlements(ctx context.Context, a Actor, page int64, idx string) (rows []SolSettlement, err error) {
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return nil, err
	}
	return s.merchantSettlements(ctx, p.MerchantID, page, idx)
}

func (s *Service) merchantSettlements(ctx context.Context, merchantID, page int64, idx string) (rows []SolSettlement, err error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	query := settlementSelect + " WHERE s.merchant_id=? AND s.submitted_at IS NOT NULL"
	args := []any{merchantID}
	if idx != "" {
		id, e := s.Decode(SolSettlementRealm, idx)
		if e != nil || id <= 0 {
			return nil, apperror.New(apperror.InvalidArgument, e)
		}
		query += " AND s.id=?"
		args = append(args, id)
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, query+" ORDER BY s.submitted_at DESC,s.id DESC LIMIT ? OFFSET ?", append(args, PageSize, (page-1)*PageSize)...)
	return rows, err
}

func (s *Service) PendingSolSettlements(ctx context.Context, a Actor, q QueuePage) (rows []SolSettlement, err error) {
	focus, err := s.adminFocus(ctx, a, q, SolSettlementRealm)
	if err != nil {
		return nil, err
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, settlementSelect+` WHERE (?=0 OR s.id=?) AND s.state IN (?,?,?,?,?,?)
 ORDER BY s.submitted_at,s.id LIMIT ? OFFSET ?`, focus, focus, SettlementPending, SettlementApproved, SettlementRequested, SettlementPaying, SettlementFeeReview, SettlementRetryReady, PageSize, (q.Page-1)*PageSize)
	return rows, err
}
