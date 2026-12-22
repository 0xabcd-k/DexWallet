package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	usermodel "github.com/0xabcd-k/DexWallet/backend/model/user"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Preflight checks the confirmed net amount against a fresh network snapshot.
type SettlementPreflight interface {
	CheckTONUSDTSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONUSDTWithdrawalPreview, error)
	CheckTONSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONWithdrawalPreview, error)
	chainassets.NileTransferChecker
	SolReturnTransfer(context.Context, string, string, string, string) (chainassets.SolReturnTransfer, error)
	CheckBaseSettlement(context.Context, chainassets.BaseSettlementTerms) (chainassets.BaseSettlementPlan, error)
}

func (s *Service) ApproveSolSettlement(ctx context.Context, a Actor, chain SettlementPreflight, idx, quoteIdx, reason string) (SolSettlement, error) {
	if !reasonOK(reason) {
		return SolSettlement{}, apperror.New(apperror.InvalidArgument, nil)
	}
	return s.advanceSolSettlement(ctx, a, chain, idx, quoteIdx, strings.TrimSpace(reason), actionApproveSettlement)
}

// The settlement row itself is the unique durable work item. No request
// creates a signed transaction, releases the hold or records settlement.
func (s *Service) RequestSolPayout(ctx context.Context, a Actor, chain SettlementPreflight, idx, quoteIdx string) (SolSettlement, error) {
	return s.advanceSolSettlement(ctx, a, chain, idx, quoteIdx, "", actionRequestSolPayout)
}

func (m *store) lockSettlementOwner(ctx context.Context, merchant int64) error {
	var owner int64
	if err := m.conn.QueryRowCtx(ctx, &owner, `SELECT e.main_account_id FROM merchant_enterprise e
 JOIN merchant_profile p ON p.enterprise_id=e.id WHERE p.id=?`, merchant); err != nil {
		return err
	}
	u, err := m.find(ctx, Merchant, owner, true)
	if err != nil {
		return err
	}
	p, err := m.onboarding(ctx, owner, true)
	if err != nil {
		return err
	}
	if u.Status != usermodel.StatusActive || u.MustChangePassword != 0 || p.MerchantID != merchant || p.State != Active {
		return apperror.New(apperror.Conflict, errors.New("merchant disabled or paused"))
	}
	return nil
}

func (s *Service) advanceSolSettlement(ctx context.Context, a Actor, chain SettlementPreflight, idx, quoteIdx, reason, action string) (r SolSettlement, err error) {
	if _, err = s.check(ctx, s.store, a, true, false); err != nil {
		return r, err
	}
	if quoteIdx == "" {
		return r, apperror.New(apperror.InvalidArgument, nil)
	}
	original, err := s.readSolSettlement(ctx, idx)
	if err != nil {
		return r, err
	}
	approving := action == actionApproveSettlement
	expected := SettlementApproved
	if approving {
		expected = SettlementPending
	}
	// Check the exact reviewed revision both before RPC and after the locks.
	// An identical replay can be read back even after the deadline has passed.
	validate := func(row SolSettlement) (bool, error) {
		if !s.matchesSettlementQuote(row, quoteIdx) {
			return false, apperror.New(apperror.Conflict, errors.New("settlement quote changed"))
		}
		if approving && row.ReviewReason == reason && (row.State == SettlementApproved || row.State == SettlementRequested) ||
			!approving && row.State == SettlementRequested {
			return true, nil
		}
		if !s.settlementRoute(row) {
			return false, apperror.New(apperror.PermissionDenied, nil)
		}
		if row.State != expected || !time.Now().Before(row.ExpiresAt) {
			return false, apperror.New(apperror.Conflict, errors.New("wrong settlement state or expired quote"))
		}
		return false, nil
	}
	if replay, e := validate(original); e != nil || replay {
		return original, e
	}
	var plan chainassets.SolReturnTransfer
	var base chainassets.BaseSettlementPlan
	var nile chainassets.NileTransferPlan
	var tonExpiry time.Time
	var tonBudget int64
	if original.AssetId == chainassets.TONDepositTestUSDT {
		token, e := chain.CheckTONUSDTSettlement(ctx, s.tonSettlementPreview, original.Recipient, original.TonPublicKey, original.NetTokenAtoms)
		if errors.Is(e, chainassets.ErrTONWithdrawalFeeBudget) {
			return r, apperror.New(apperror.Conflict, e)
		}
		if e != nil {
			return r, e
		}
		if !tonUSDTSettlementAllowed(original, token, original.FeeCapNano) {
			return r, apperror.New(apperror.Conflict, errors.New("TON USDT settlement requires new authorization"))
		}
		tonExpiry, tonBudget = token.ExpiresAt, token.Budget.Shift(9).IntPart()
	} else if original.AssetId == chainassets.TONTestnetNative {
		ton, err := chain.CheckTONSettlement(ctx, s.tonSettlementPreview, original.Recipient, original.TonPublicKey, original.SentNano)
		if errors.Is(err, chainassets.ErrTONWithdrawalFeeBudget) {
			return r, apperror.New(apperror.Conflict, err)
		}
		if err != nil {
			return r, err
		}
		if !tonSettlementAllowed(original, ton, original.FeeCapNano) {
			return r, apperror.New(apperror.Conflict, nil)
		}
		tonExpiry, tonBudget = ton.ExpiresAt, ton.FeeBudget.Shift(9).IntPart()
	} else if chainassets.IsNileWithdrawalAsset(original.AssetId) {
		nile, err = checkNileSettlement(ctx, chain, original, original.FeeCapSun)
		if errors.Is(err, chainassets.ErrNileWithdrawalTermsChanged) {
			return r, apperror.New(apperror.Conflict, err)
		}
		if err != nil {
			return r, apperror.New(apperror.ServiceUnavailable, err)
		}
	} else if chainassets.IsBaseWithdrawalAsset(original.AssetId) {
		base, err = chain.CheckBaseSettlement(ctx, baseSettlementTerms(original, original.FeeCapWei))
		if errors.Is(err, chainassets.ErrBaseWithdrawalTermsChanged) {
			return r, apperror.New(apperror.Conflict, err)
		}
		if err != nil {
			return r, apperror.New(apperror.ServiceUnavailable, err)
		}
	} else {
		plan, err = chain.SolReturnTransfer(ctx, original.AssetId, original.Sender, original.Recipient, settlementAtoms(original))
		if err != nil {
			return r, apperror.New(apperror.ServiceUnavailable, err)
		}
		if !settlementPlanAllowed(original, plan) {
			return r, apperror.New(apperror.Conflict, errors.New("settlement requires a new fee authorization"))
		}
	}
	err = s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		m := s.store.session(tx)
		if _, e := s.check(ctx, m, a, true, true); e != nil {
			return e
		}
		if e := m.lockSettlementOwner(ctx, original.MerchantId); e != nil {
			return e
		}
		var e error
		r, e = m.lockSolSettlement(ctx, original.Id)
		if e != nil {
			return e
		}
		if replay, e := validate(r); e != nil || replay {
			return e
		}
		if !sameSettlementTerms(original, r) {
			return apperror.New(apperror.Conflict, errors.New("settlement changed during treasury check"))
		}
		if e = m.verifySettlementHold(ctx, r); e != nil {
			return e
		}
		if _, e = verifySettlementConsent(ctx, tx, r); e != nil {
			return e
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		if !now.Before(r.ExpiresAt) {
			return apperror.New(apperror.Conflict, errors.New("settlement quote expired during review"))
		}
		if chainassets.IsTONWithdrawalAsset(r.AssetId) && !now.Before(tonExpiry) {
			return apperror.New(apperror.Conflict, nil)
		}
		if chainassets.IsNileWithdrawalAsset(r.AssetId) && !now.Before(nile.ExpiresAt) {
			return apperror.New(apperror.Conflict, nil)
		}
		if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
			if !now.Before(base.ExpiresAt) || !base.FeeBudgetWei.IsPositive() || base.FeeBudgetWei.GreaterThan(r.FeeCapWei) {
				return apperror.New(apperror.Conflict, nil)
			}
		}
		before := r
		if approving {
			r.State, r.ReviewReason, r.ReviewedAt = SettlementApproved, reason, sql.NullTime{Time: now, Valid: true}
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,review_reason=?,reviewed_at=? WHERE id=?", r.State, reason, now, r.Id)
		} else if chainassets.IsTONWithdrawalAsset(r.AssetId) {
			r.State, r.RequestedAt, r.RequestFeeNano = SettlementRequested, sql.NullTime{Time: now, Valid: true}, tonBudget
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,requested_at=?,request_fee_nano=? WHERE id=?", r.State, now, r.RequestFeeNano, r.Id)
		} else if chainassets.IsNileWithdrawalAsset(r.AssetId) {
			r.State, r.RequestedAt, r.RequestFeeSun = SettlementRequested, sql.NullTime{Time: now, Valid: true}, nile.BudgetSun
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,requested_at=?,request_fee_sun=? WHERE id=?", r.State, now, r.RequestFeeSun, r.Id)
		} else if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
			r.State, r.RequestedAt, r.RequestFeeWei = SettlementRequested, sql.NullTime{Time: now, Valid: true}, base.FeeBudgetWei
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,requested_at=?,request_fee_wei=? WHERE id=?", r.State, now, r.RequestFeeWei, r.Id)
		} else {
			r.State, r.RequestedAt, r.RequestFeeLamports = SettlementRequested, sql.NullTime{Time: now, Valid: true}, plan.Fee
			_, e = tx.ExecCtx(ctx, "UPDATE merchant_sol_settlement SET state=?,requested_at=?,request_fee_lamports=? WHERE id=?", r.State, now, plan.Fee, r.Id)
		}
		if e != nil {
			return e
		}
		return s.auditSettlement(ctx, m, a, action, before, r, reason)
	})
	if err != nil {
		err = s.failure(ctx, a, action, SolSettlementRealm, &Account{Id: original.Id}, reason, err)
	}
	return r, err
}

func verifySettlementConsent(ctx context.Context, tx sqlx.Session, r SolSettlement) (settlementPrices, error) {
	var consent bool
	if e := tx.QueryRowCtx(ctx, &consent, `SELECT accepted_at IS NOT NULL AND fee_policy=? FROM merchant_sol_settlement_quote
 WHERE settlement_id=? AND id=? FOR UPDATE`, SettlementPolicy(r.AssetId), r.Id, r.AcceptedQuoteId.Int64); e != nil {
		return settlementPrices{}, e
	}
	if !consent {
		return settlementPrices{}, apperror.New(apperror.Conflict, errors.New("missing settlement consent"))
	}
	return settlementRatesFor(r)
}

func settlementAtoms(r SolSettlement) string {
	if r.NetTokenAtoms > 0 {
		return strconv.FormatInt(r.NetTokenAtoms, 10)
	}
	return strconv.FormatInt(r.NetLamports, 10)
}

func settlementPlanAllowed(r SolSettlement, plan chainassets.SolReturnTransfer) bool {
	if plan.Fee <= 0 || plan.Fee > r.FeeCapLamports-r.UsedFeeLamports || plan.Funding < 0 || plan.Funding > r.FundingCapLamports {
		return false
	}
	if plan.CreateATA {
		return r.NetTokenAtoms > 0
	}
	return plan.Funding == 0
}

func sameSettlementTerms(a, b SolSettlement) bool {
	return a.AcceptedQuoteId == b.AcceptedQuoteId && a.MerchantId == b.MerchantId && a.Sender == b.Sender && a.Recipient == b.Recipient &&
		a.TonPublicKey == b.TonPublicKey && a.SentNano == b.SentNano && a.EstimatedGainNano == b.EstimatedGainNano &&
		a.EstimatedFundingNano == b.EstimatedFundingNano && a.FeeCapNano == b.FeeCapNano && a.EstimatedFeeNano == b.EstimatedFeeNano && a.UsdPerTon == b.UsdPerTon &&
		a.EnergyLimitSun == b.EnergyLimitSun && a.EstimatedEnergySun == b.EstimatedEnergySun && a.UsdPerTrx == b.UsdPerTrx && a.NetSun == b.NetSun && a.FeeCapSun == b.FeeCapSun &&
		a.EstimatedFeeSun == b.EstimatedFeeSun && a.FirstReceiptFeeSun == b.FirstReceiptFeeSun && a.ActivationFeeSun == b.ActivationFeeSun &&
		a.UsdPerEth == b.UsdPerEth && a.NetWei.Equal(b.NetWei) && a.FeeCapWei.Equal(b.FeeCapWei) && a.FirstReceiptFeeWei.Equal(b.FirstReceiptFeeWei) &&
		a.Network == b.Network && a.AssetId == b.AssetId && a.NetLamports == b.NetLamports && a.NetTokenAtoms == b.NetTokenAtoms &&
		a.UsdPerSol == b.UsdPerSol && a.UsdPerToken == b.UsdPerToken && a.FeeCapLamports == b.FeeCapLamports &&
		a.FundingCapLamports == b.FundingCapLamports && a.AmountUsd.Equal(b.AmountUsd)
}

func tonSettlementAllowed(r SolSettlement, q chainassets.TONWithdrawalPreview, budget int64) bool {
	return q.Sender == r.Sender && q.Recipient == r.Recipient && q.PublicKey == r.TonPublicKey && q.Sent.Equal(decimal.New(r.SentNano, -9)) &&
		q.FeeBudget.IsPositive() && q.FeeBudget.LessThanOrEqual(decimal.New(budget, -9)) &&
		!q.PlatformFee.IsNegative() && q.PlatformFee.LessThanOrEqual(q.FeeBudget) && q.EstimatedGain.IsPositive()
}

func tonUSDTSettlementAllowed(r SolSettlement, q chainassets.TONUSDTWithdrawalPreview, budget int64) bool {
	return q.Sender == r.Sender && q.Recipient == r.Recipient && q.PublicKey == r.TonPublicKey && q.NetUSDT.Equal(decimal.New(r.NetTokenAtoms, -6)) &&
		q.Budget.IsPositive() && q.Budget.LessThanOrEqual(decimal.New(budget, -9)) && !q.NetworkFee.IsNegative() && !q.AccountFunding.IsNegative() &&
		q.NetworkFee.Add(q.AccountFunding).LessThanOrEqual(q.Budget) && (r.EstimatedFundingNano > 0 || q.AccountFunding.IsZero())
}
