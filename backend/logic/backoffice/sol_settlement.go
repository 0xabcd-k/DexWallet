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
	QuoteSolWithdrawal(context.Context, int64, string, string, decimal.Decimal) (chainassets.WithdrawalTerms, error)
}

// A quote has no spending authority. Only the server chooses the merchant,
// approved destination and treasury. Never hold database locks across RPCs.
func (s *Service) QuoteSolSettlement(ctx context.Context, a Actor, chain SolSettlementQuoter, version int64, raw string) (row SolSettlement, err error) {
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
	terms, err := chain.QuoteSolWithdrawal(ctx, -v.MerchantID, s.settlementTreasury, v.Address.Address, amount)
	if err != nil {
		return row, err
	}
	if !terms.NetAtoms.BigInt().IsInt64() || !terms.FeeAtoms.BigInt().IsInt64() {
		return row, apperror.New(apperror.InvalidArgument, errors.New("settlement exceeds supported lamports"))
	}
	row = SolSettlement{MerchantId: v.MerchantID, AddressVersion: version, Network: v.Address.Network, AssetId: v.Address.AssetId,
		Recipient: v.Address.Address, Sender: s.settlementTreasury, AmountUsd: amount, UsdPerSol: terms.Rate.String(),
		RateSource: terms.RateSource, RateVersion: terms.RateVersion, NetLamports: terms.NetAtoms.IntPart(),
		FeeCapLamports: terms.FeeAtoms.IntPart(), ExpiresAt: terms.ExpiresAt, State: SettlementQuoted}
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
	err = m.conn.QueryRowCtx(ctx, &row, "SELECT * FROM merchant_sol_settlement WHERE id=? FOR UPDATE", id)
	if errors.Is(err, sqlx.ErrNotFound) {
		err = apperror.New(apperror.NotFound, err)
	}
	return row, err
}

func (s *Service) ApplySolSettlement(ctx context.Context, a Actor, idx string) (row SolSettlement, err error) {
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
		if !s.settlementApplications || p.State != Active {
			return apperror.New(apperror.PermissionDenied, nil)
		}
		target, e := m.currentSettlementAddress(ctx, p.MerchantID, true)
		if e != nil {
			return e
		}
		if target.Version != row.AddressVersion || target.Network != row.Network || target.AssetId != row.AssetId || target.Address != row.Recipient || row.Sender != s.settlementTreasury || row.State != SettlementQuoted {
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
		row.State, row.SubmittedAt = SettlementPending, sql.NullTime{Time: now, Valid: true}
		if _, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,submitted_at=? WHERE id=?", row.State, now, id); e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionApplySettlement, SolSettlementRealm, &Account{Id: id}, SettlementQuoted, row.State, "", ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionApplySettlement, SolSettlementRealm, &Account{Id: id}, "", err)
	}
	return row, err
}

// Rejection only applies before any payout task exists. A disabled application
// switch must not prevent release of an existing pending reservation.
func (s *Service) RejectSolSettlement(ctx context.Context, a Actor, idx, reason string) (row SolSettlement, err error) {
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
		if row.State == SettlementRejected && row.ReviewReason == reason {
			return nil
		}
		if row.State != SettlementPending {
			return apperror.New(apperror.Conflict, nil)
		}
		res, e := tx.ExecCtx(ctx, `UPDATE merchant_payable SET settlement_held_usd=settlement_held_usd-?
    WHERE merchant_id=? AND settlement_held_usd>=?`, row.AmountUsd, row.MerchantId, row.AmountUsd)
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
		row.State, row.ReviewReason = SettlementRejected, reason
		row.ReviewedAt = sql.NullTime{Time: time.Now().UTC().Truncate(time.Millisecond), Valid: true}
		if _, e = tx.ExecCtx(ctx, `UPDATE merchant_sol_settlement SET state=?,review_reason=?,reviewed_at=? WHERE id=?`, row.State, reason, row.ReviewedAt, id); e != nil {
			return e
		}
		return s.audit(ctx, m, a, actionRejectSettlement, SolSettlementRealm, &Account{Id: id}, SettlementPending, row.State, reason, ResultSuccess)
	})
	if err != nil {
		err = s.failure(ctx, a, actionRejectSettlement, SolSettlementRealm, &Account{Id: id}, reason, err)
	}
	return row, err
}

func (s *Service) OwnSolSettlements(ctx context.Context, a Actor, page int64) (rows []SolSettlement, err error) {
	p, err := s.OwnOnboarding(ctx, a)
	if err != nil {
		return nil, err
	}
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, `SELECT * FROM merchant_sol_settlement WHERE merchant_id=? AND submitted_at IS NOT NULL
 ORDER BY submitted_at DESC,id DESC LIMIT ? OFFSET ?`, p.MerchantID, PageSize, (page-1)*PageSize)
	return rows, err
}

func (s *Service) PendingSolSettlements(ctx context.Context, a Actor, page int64) (rows []SolSettlement, err error) {
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return nil, err
	}
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, `SELECT * FROM merchant_sol_settlement WHERE state=?
 ORDER BY submitted_at,id LIMIT ? OFFSET ?`, SettlementPending, PageSize, (page-1)*PageSize)
	return rows, err
}
