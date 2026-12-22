package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	TONUSDTSettlementGasPolicy        = "ton_usdt_actual_shared_v1"
	TONSettlementGasPolicy            = "ton_actual_shared_v1"
	NileUSDTSettlementGasPolicy       = "nile_usdt_actual_shared_v1"
	NileTRXSettlementGasPolicy        = "nile_trx_actual_shared_v1"
	BaseUSDCSettlementGasPolicy       = "base_usdc_actual_shared_v1"
	BaseETHSettlementGasPolicy        = "base_eth_actual_shared_v1"
	SolSettlementQuoteRealm     Realm = "settlement_quote"
	SolSettlementGasPolicy            = "sol_actual_shared_v1"
	USDCSettlementGasPolicy           = "usdc_actual_shared_v1"
	TestUSDTSettlementGasPolicy       = "test_usdt_actual_shared_v1"
	SettlementApproved                = "approved"
	SettlementRequested               = "requested"
	actionConfirmSettlement           = "confirm_sol_settlement"
	actionApproveSettlement           = "approve_sol_settlement"
	actionRequestSolPayout            = "request_sol_payout"
)

// Keep the original application unchanged. A draft never changes the price
// visible to either party until the merchant accepts it in the hold transaction.
const settlementSelect = `SELECT s.id,s.merchant_id,s.address_version,s.network,s.asset_id,s.recipient,s.sender,s.amount_usd,
 COALESCE(q.estimated_funding_nano,s.estimated_funding_nano) estimated_funding_nano,s.actual_funding_nano,
 COALESCE(q.usd_per_ton,s.usd_per_ton) usd_per_ton,COALESCE(q.sent_nano,s.sent_nano) sent_nano,
 COALESCE(q.estimated_gain_nano,s.estimated_gain_nano) estimated_gain_nano,COALESCE(q.fee_cap_nano,s.fee_cap_nano) fee_cap_nano,
 COALESCE(q.estimated_fee_nano,s.estimated_fee_nano) estimated_fee_nano,s.ton_public_key,s.ton_intent_id,s.used_fee_nano,
 s.network_fee_nano,s.request_fee_nano,s.actual_gain_nano,s.platform_storage_nano,
 COALESCE(q.energy_limit_sun,s.energy_limit_sun) energy_limit_sun,COALESCE(q.estimated_energy_sun,s.estimated_energy_sun) estimated_energy_sun,
 COALESCE(q.usd_per_trx,s.usd_per_trx) usd_per_trx,COALESCE(q.net_sun,s.net_sun) net_sun,COALESCE(q.fee_cap_sun,s.fee_cap_sun) fee_cap_sun,
 COALESCE(q.estimated_fee_sun,s.estimated_fee_sun) estimated_fee_sun,COALESCE(q.activation_fee_sun,s.activation_fee_sun) activation_fee_sun,
 COALESCE(q.first_receipt_fee_sun,s.first_receipt_fee_sun) first_receipt_fee_sun,s.tron_payout_id,s.request_fee_sun,s.used_fee_sun,s.network_fee_sun,
 COALESCE(q.usd_per_eth,s.usd_per_eth) usd_per_eth,COALESCE(q.net_wei,s.net_wei) net_wei,COALESCE(q.fee_cap_wei,s.fee_cap_wei) fee_cap_wei,
 COALESCE(q.first_receipt_fee_wei,s.first_receipt_fee_wei) first_receipt_fee_wei,
 s.base_payout_id,s.used_fee_wei,s.network_fee_wei,s.request_fee_wei,
 COALESCE(q.net_token_atoms,s.net_token_atoms) net_token_atoms,COALESCE(q.usd_per_token,s.usd_per_token) usd_per_token,
 COALESCE(q.funding_cap_lamports,s.funding_cap_lamports) funding_cap_lamports,s.funded_lamports,
 COALESCE(q.usd_per_sol,s.usd_per_sol) usd_per_sol,COALESCE(q.rate_source,s.rate_source) rate_source,
 COALESCE(q.rate_version,s.rate_version) rate_version,COALESCE(q.net_lamports,s.net_lamports) net_lamports,
 COALESCE(q.fee_cap_lamports,s.fee_cap_lamports) fee_cap_lamports,COALESCE(q.expires_at,s.expires_at) expires_at,
 s.payout_id,s.payout_signature,s.used_fee_lamports,s.network_fee_lamports,s.charged_usd,s.closed_at,
 s.state,s.submitted_at,s.reviewed_at,s.review_reason,s.accepted_quote_id,s.requested_at,s.request_fee_lamports
 FROM merchant_sol_settlement s LEFT JOIN merchant_sol_settlement_quote q ON q.id=s.accepted_quote_id`

type SettlementReview struct {
	QuoteIdx, ExpectedState, PayoutSignature, Reason string
}

func (s *Service) SettlementReviewEnabled(asset string) bool {
	switch SettlementPolicy(asset) {
	case TONUSDTSettlementGasPolicy:
		return s.tonUSDTSettlements
	case TONSettlementGasPolicy:
		return s.tonSettlements
	case NileUSDTSettlementGasPolicy:
		return s.nileUSDTSettlements
	case NileTRXSettlementGasPolicy:
		return s.nileTRXSettlements
	case BaseUSDCSettlementGasPolicy:
		return s.baseUSDCSettlements
	case BaseETHSettlementGasPolicy:
		return s.baseETHSettlements
	case SolSettlementGasPolicy:
		return s.settlementReview
	case USDCSettlementGasPolicy:
		return s.usdcSettlements
	case TestUSDTSettlementGasPolicy:
		return s.testUSDTSettlements && asset == s.settlementTestUSDTAsset
	default:
		return false
	}
}

type SettlementConsent struct{ FeePolicy, FundingCapSOL, EstimatedFundingTON string }

func SettlementPolicy(asset string) string {
	switch asset {
	case chainassets.TONDepositTestUSDT:
		return TONUSDTSettlementGasPolicy
	case chainassets.TONTestnetNative:
		return TONSettlementGasPolicy
	case chainassets.NileWithdrawalUSDT:
		return NileUSDTSettlementGasPolicy
	case chainassets.TRONNileTRX:
		return NileTRXSettlementGasPolicy
	case baseusdc.AssetID:
		return BaseUSDCSettlementGasPolicy
	case chainassets.BaseSepoliaETH:
		return BaseETHSettlementGasPolicy
	case chainassets.SolanaDevnetSOL:
		return SolSettlementGasPolicy
	case chainassets.SolanaDevnetUSDC:
		return USDCSettlementGasPolicy
	default:
		if _, ok := chainassets.SolanaTokenMint(asset); ok {
			return TestUSDTSettlementGasPolicy
		}
		return ""
	}
}

func (c SettlementConsent) matches(asset string, funding, tonFunding int64) bool {
	if c.FeePolicy == "" || c.FeePolicy != SettlementPolicy(asset) {
		return false
	}
	if tonFunding > 0 {
		return asset == chainassets.TONDepositTestUSDT && c.FundingCapSOL == "" && c.EstimatedFundingTON == decimal.New(tonFunding, -9).String()
	}
	if c.EstimatedFundingTON != "" {
		return false
	}
	if funding == 0 {
		return c.FundingCapSOL == ""
	}
	return funding > 0 && (c.FeePolicy == USDCSettlementGasPolicy || c.FeePolicy == TestUSDTSettlementGasPolicy) && c.FundingCapSOL == decimal.New(funding, -9).String()
}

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

func previousSettlementPayout(r SolSettlement) int64 {
	if r.TonIntentId.Valid {
		return r.TonIntentId.Int64
	}
	if r.TronPayoutId.Valid {
		return r.TronPayoutId.Int64
	}
	if r.BasePayoutId.Valid {
		return r.BasePayoutId.Int64
	}
	return r.PayoutId.Int64
}

func settlementQuote(r SolSettlement) model.MerchantSolSettlementQuote {
	return model.MerchantSolSettlementQuote{SettlementId: r.Id, PreviousId: r.AcceptedQuoteId.Int64, PreviousPayoutId: previousSettlementPayout(r),
		EstimatedFundingNano: r.EstimatedFundingNano, UsdPerTon: r.UsdPerTon, SentNano: r.SentNano, EstimatedGainNano: r.EstimatedGainNano, FeeCapNano: r.FeeCapNano, EstimatedFeeNano: r.EstimatedFeeNano,
		EnergyLimitSun: r.EnergyLimitSun, EstimatedEnergySun: r.EstimatedEnergySun, UsdPerTrx: r.UsdPerTrx, NetSun: r.NetSun, FeeCapSun: r.FeeCapSun, EstimatedFeeSun: r.EstimatedFeeSun,
		ActivationFeeSun: r.ActivationFeeSun, FirstReceiptFeeSun: r.FirstReceiptFeeSun,
		UsdPerEth: r.UsdPerEth, NetWei: r.NetWei, FeeCapWei: r.FeeCapWei, FirstReceiptFeeWei: r.FirstReceiptFeeWei,
		UsdPerSol: r.UsdPerSol, RateSource: r.RateSource, RateVersion: r.RateVersion,
		NetLamports: r.NetLamports, NetTokenAtoms: r.NetTokenAtoms, UsdPerToken: r.UsdPerToken,
		FundingCapLamports: r.FundingCapLamports, FeeCapLamports: r.FeeCapLamports,
		ExpiresAt: r.ExpiresAt, FeePolicy: SettlementPolicy(r.AssetId)}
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

func (s *Service) settlementSender(asset string) string {
	if chainassets.IsTONWithdrawalAsset(asset) {
		return s.tonSettlementPreview.Treasury
	}
	if chainassets.IsNileWithdrawalAsset(asset) {
		return s.nileSettlementTreasury
	}
	if chainassets.IsBaseWithdrawalAsset(asset) {
		return s.baseSettlementTreasury
	}
	return s.settlementTreasury
}

func (s *Service) settlementRoute(r SolSettlement) bool {
	if chainassets.IsTONWithdrawalAsset(r.AssetId) {
		return s.SettlementReviewEnabled(r.AssetId) && r.Network == chainassets.TONTestnet && r.Sender == s.tonSettlementPreview.Treasury
	}
	if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		return s.SettlementReviewEnabled(r.AssetId) && r.Network == chainassets.TRONNile && r.Sender == s.nileSettlementTreasury
	}
	if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		return s.SettlementReviewEnabled(r.AssetId) && r.Network == chainassets.BaseSepolia && r.Sender == s.baseSettlementTreasury
	}
	return s.SettlementReviewEnabled(r.AssetId) && r.Sender == s.settlementTreasury && r.Network == chainassets.SolanaDevnet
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
	if err = s.priceSolSettlement(ctx, chain, &r); err != nil {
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
	r.RequestFeeNano, r.TonIntentId = 0, sql.NullInt64{}
	r.RequestFeeSun, r.TronPayoutId = 0, sql.NullInt64{}
	r.RequestFeeWei, r.BasePayoutId = decimal.Zero, sql.NullInt64{}
	r.PayoutSignature, r.PayoutId = "", sql.NullInt64{}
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

func (s *Service) ConfirmSolSettlement(ctx context.Context, a Actor, idx, quoteIdx string, consent SettlementConsent) (r SolSettlement, err error) {
	id, e := s.Decode(SolSettlementRealm, idx)
	if e != nil {
		return r, apperror.New(apperror.InvalidArgument, e)
	}
	qid, e := s.Decode(SolSettlementQuoteRealm, quoteIdx)
	if e != nil || consent.FeePolicy == "" {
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
			if !consent.matches(r.AssetId, r.FundingCapLamports, r.EstimatedFundingNano) {
				return apperror.New(apperror.Conflict, nil)
			}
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
		if q.AcceptedAt.Valid || q.FeePolicy != consent.FeePolicy || !consent.matches(r.AssetId, q.FundingCapLamports, q.EstimatedFundingNano) || q.PreviousId != r.AcceptedQuoteId.Int64 || q.PreviousPayoutId != previousSettlementPayout(r) {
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
    review_reason='',requested_at=NULL,request_fee_nano=0,ton_intent_id=NULL,used_fee_nano=0,request_fee_sun=0,tron_payout_id=NULL,used_fee_sun=0,request_fee_lamports=0,request_fee_wei=0,base_payout_id=NULL,used_fee_wei=0,payout_id=NULL,payout_signature='',used_fee_lamports=0 WHERE id=?`, qid, SettlementPending, id); e != nil {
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

func (s *Service) priceSolSettlement(ctx context.Context, chain SolSettlementQuoter, r *SolSettlement) error {
	if r.AssetId == chainassets.TONDepositTestUSDT {
		q, err := chain.PreviewTONUSDTSettlement(ctx, -r.MerchantId, s.tonSettlementPreview, r.Recipient, r.TonPublicKey, settlementRemaining(*r))
		if err != nil {
			return err
		}
		if q.Sender != r.Sender || q.Recipient != r.Recipient || !q.Budget.Equal(decimal.New(s.tonSettlementPreview.JettonFeeBudgetNano, -9)) {
			return apperror.New(apperror.Conflict, errors.New("TON USDT settlement recipient or budget changed"))
		}
		for _, atoms := range []decimal.Decimal{q.NetUSDT.Shift(6), q.NetworkFee.Shift(9), q.AccountFunding.Shift(9)} {
			if !atoms.IsInteger() || !atoms.BigInt().IsInt64() || atoms.IsNegative() {
				return apperror.New(apperror.ServiceUnavailable, errors.New("invalid TON USDT settlement amount"))
			}
		}
		r.RateVersion, r.RateSource = q.RateVersion, q.RateSource
		r.UsdPerTon, r.UsdPerToken = q.USDPerTON.String(), q.USDPerUSDT.String()
		r.TonPublicKey, r.NetTokenAtoms = q.PublicKey, q.NetUSDT.Shift(6).IntPart()
		r.FeeCapNano, r.EstimatedFeeNano, r.EstimatedFundingNano, r.UsedFeeNano = s.tonSettlementPreview.JettonFeeBudgetNano, q.NetworkFee.Shift(9).IntPart(), q.AccountFunding.Shift(9).IntPart(), 0
		r.ExpiresAt = q.ExpiresAt.UTC().Truncate(time.Millisecond)
		_, err = settlementRatesFor(*r)
		return err
	}
	if r.AssetId == chainassets.TONTestnetNative {
		q, err := chain.PreviewTONWithdrawal(ctx, -r.MerchantId, s.tonSettlementPreview, r.Recipient, r.TonPublicKey, settlementRemaining(*r))
		if err != nil {
			return err
		}
		if q.Sender != r.Sender || q.Recipient != r.Recipient || !q.FeeBudget.Equal(decimal.New(s.tonSettlementPreview.FeeBudgetNano, -9)) || !q.Sent.Sub(q.RecipientFee).Equal(q.EstimatedGain) {
			return apperror.New(apperror.Conflict, errors.New("TON settlement recipient or budget changed"))
		}
		for _, value := range []decimal.Decimal{q.Sent, q.EstimatedGain, q.PlatformFee} {
			if !value.Shift(9).IsInteger() || !value.Shift(9).BigInt().IsInt64() {
				return apperror.New(apperror.ServiceUnavailable, errors.New("invalid TON settlement amount"))
			}
		}
		r.RateVersion, r.RateSource, r.UsdPerTon = q.RateVersion, q.RateSource, q.USDPerTON.String()
		r.TonPublicKey, r.SentNano, r.EstimatedGainNano = q.PublicKey, q.Sent.Shift(9).IntPart(), q.EstimatedGain.Shift(9).IntPart()
		r.FeeCapNano, r.EstimatedFeeNano, r.UsedFeeNano = s.tonSettlementPreview.FeeBudgetNano, q.PlatformFee.Shift(9).IntPart(), 0
		r.ExpiresAt = q.ExpiresAt.UTC().Truncate(time.Millisecond)
		_, err = settlementRatesFor(*r)
		return err
	}
	var terms chainassets.WithdrawalTerms
	var err error
	if r.AssetId == chainassets.NileWithdrawalUSDT {
		r.EnergyLimitSun = s.nileSettlementUSDTEnergyLimitSun
		terms, err = chain.QuoteNileUSDTWithdrawal(ctx, -r.MerchantId, r.Sender, r.Recipient, settlementRemaining(*r), r.EnergyLimitSun)
	} else {
		terms, err = chain.QuoteWithdrawal(ctx, -r.MerchantId, r.AssetId, r.Sender, r.Recipient, settlementRemaining(*r))
	}
	if err != nil {
		return err
	}
	if !terms.Rate.IsPositive() || !terms.FeeAtoms.IsPositive() || !terms.NetAtoms.IsPositive() ||
		!terms.NetAtoms.IsInteger() || !terms.FeeAtoms.IsInteger() {
		return apperror.New(apperror.ServiceUnavailable, errors.New("invalid settlement terms"))
	}
	r.RateVersion, r.RateSource = terms.RateVersion, terms.RateSource
	r.ExpiresAt = terms.ExpiresAt.UTC().Truncate(time.Millisecond)
	if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		for _, value := range []decimal.Decimal{terms.NetAtoms, terms.FeeAtoms, terms.EstimatedFeeAtoms, terms.FirstReceiptFeeAtoms} {
			if !value.IsInteger() || !value.BigInt().IsInt64() || value.IsNegative() {
				return apperror.New(apperror.ServiceUnavailable, errors.New("invalid Nile settlement amount"))
			}
		}
		r.FeeCapSun, r.UsedFeeSun = terms.FeeAtoms.IntPart(), 0
		if r.AssetId == chainassets.NileWithdrawalUSDT {
			r.UsdPerToken, r.UsdPerTrx = terms.Rate.String(), terms.GasRate.String()
			r.NetTokenAtoms, r.EstimatedEnergySun = terms.NetAtoms.IntPart(), terms.EstimatedEnergySun
		} else {
			r.UsdPerTrx, r.NetSun = terms.Rate.String(), terms.NetAtoms.IntPart()
		}
		r.EstimatedFeeSun, r.ActivationFeeSun, r.FirstReceiptFeeSun = terms.EstimatedFeeAtoms.IntPart(), terms.ActivationFeeSun, terms.FirstReceiptFeeAtoms.IntPart()
		_, err = settlementRatesFor(*r)
		return err
	}
	if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		r.FeeCapWei, r.UsedFeeWei = terms.FeeAtoms, decimal.Zero
		if r.AssetId == baseusdc.AssetID {
			if !terms.NetAtoms.BigInt().IsInt64() || !terms.FirstReceiptFeeAtoms.IsInteger() {
				return apperror.New(apperror.ServiceUnavailable, errors.New("invalid Base USDC settlement amount"))
			}
			r.UsdPerToken, r.UsdPerEth = terms.Rate.String(), terms.GasRate.String()
			r.NetTokenAtoms, r.FirstReceiptFeeWei = terms.NetAtoms.IntPart(), terms.FirstReceiptFeeAtoms
		} else {
			r.UsdPerEth, r.NetWei = terms.Rate.String(), terms.NetAtoms
		}
		_, err = settlementRatesFor(*r)
		return err
	}
	if !terms.NetAtoms.BigInt().IsInt64() || !terms.FeeAtoms.BigInt().IsInt64() {
		return apperror.New(apperror.ServiceUnavailable, errors.New("Solana settlement amount overflow"))
	}
	r.FeeCapLamports = terms.FeeAtoms.IntPart()
	switch SettlementPolicy(r.AssetId) {
	case SolSettlementGasPolicy:
		r.UsdPerSol, r.NetLamports = terms.Rate.String(), terms.NetAtoms.IntPart()
	case USDCSettlementGasPolicy, TestUSDTSettlementGasPolicy:
		funding := terms.FirstReceiptFeeAtoms
		if !terms.GasRate.IsPositive() || !funding.IsInteger() || !funding.BigInt().IsInt64() || funding.IsNegative() || funding.IsPositive() && !terms.CreateATA {
			return apperror.New(apperror.ServiceUnavailable, errors.New("invalid SOL price or token account funding"))
		}
		r.UsdPerSol, r.UsdPerToken = terms.GasRate.String(), terms.Rate.String()
		r.NetTokenAtoms, r.FundingCapLamports = terms.NetAtoms.IntPart(), funding.IntPart()
	default:
		return apperror.New(apperror.InvalidArgument, nil)
	}
	// A new quote starts from the outstanding USD amount, excluding any fees already posted.
	r.UsedFeeLamports = 0
	_, err = settlementRatesFor(*r)
	return err
}

func settlementRemaining(r SolSettlement) decimal.Decimal { return r.AmountUsd.Sub(r.ChargedUsd) }

func settlementAsset(asset string) bool {
	return SettlementPolicy(asset) != ""
}

type settlementPrices struct{ sol, token, eth, trx, ton decimal.Decimal }

// Rebuild the original budget including fees already posted on this quote.
// The net quantity must use the maximum whole atoms left after the fee caps.
func settlementRatesFor(r SolSettlement) (settlementPrices, error) {
	var rates settlementPrices
	invalid := apperror.New(apperror.Conflict, errors.New("settlement quantity or rates differ from the authorized USD budget"))
	if chainassets.IsTONWithdrawalAsset(r.AssetId) {
		ton, err := decimal.NewFromString(r.UsdPerTon)
		if err != nil || !ton.IsPositive() || r.EstimatedFundingNano < 0 || r.EstimatedFundingNano > r.FeeCapNano-r.EstimatedFeeNano ||
			r.FeeCapNano <= 0 || r.UsedFeeNano < 0 || r.UsedFeeNano > r.FeeCapNano || r.EstimatedFeeNano < 0 || r.EstimatedFeeNano > r.FeeCapNano {
			return rates, invalid
		}
		budget := settlementRemaining(r).Add(decimal.New(r.UsedFeeNano, -9).Mul(ton).Truncate(2))
		if r.AssetId == chainassets.TONDepositTestUSDT {
			token, e := decimal.NewFromString(r.UsdPerToken)
			if e != nil || !token.IsPositive() || r.NetTokenAtoms <= 0 || r.SentNano != 0 || r.EstimatedGainNano != 0 {
				return rates, invalid
			}
			net, _ := budget.Sub(decimal.New(r.FeeCapNano, -9).Mul(ton)).Shift(6).QuoRem(token, 0)
			if !net.Equal(decimal.NewFromInt(r.NetTokenAtoms)) {
				return rates, invalid
			}
			rates.ton, rates.token = ton, token
			return rates, nil
		}
		if r.SentNano <= 0 || r.EstimatedGainNano <= 0 || r.EstimatedGainNano > r.SentNano || r.NetTokenAtoms != 0 || r.EstimatedFundingNano != 0 {
			return rates, invalid
		}
		gross, _ := budget.Shift(9).QuoRem(ton, 0)
		if !gross.Equal(decimal.NewFromInt(r.SentNano).Add(decimal.NewFromInt(r.FeeCapNano))) {
			return rates, invalid
		}
		rates.ton = ton
		return rates, nil
	}
	if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		trx, err := decimal.NewFromString(r.UsdPerTrx)
		if err != nil || !trx.IsPositive() || r.FeeCapSun <= 0 || r.UsedFeeSun < 0 || r.UsedFeeSun > r.FeeCapSun ||
			r.ActivationFeeSun < 0 || r.ActivationFeeSun > r.EstimatedFeeSun || r.EstimatedFeeSun > r.FeeCapSun ||
			r.FirstReceiptFeeSun < 0 || r.FirstReceiptFeeSun > r.EstimatedFeeSun {
			return rates, invalid
		}
		budget := settlementRemaining(r).Add(decimal.New(r.UsedFeeSun, -6).Mul(trx).Truncate(2))
		rates.trx = trx
		if r.AssetId == chainassets.NileWithdrawalUSDT {
			token, e := decimal.NewFromString(r.UsdPerToken)
			if e != nil || !token.IsPositive() || r.NetTokenAtoms <= 0 || r.NetSun != 0 || r.ActivationFeeSun != 0 ||
				r.EnergyLimitSun <= 0 || r.EnergyLimitSun >= r.FeeCapSun || r.EstimatedEnergySun < r.FirstReceiptFeeSun ||
				r.EstimatedEnergySun > r.EnergyLimitSun || r.EstimatedEnergySun > r.EstimatedFeeSun ||
				r.EstimatedFeeSun-r.EstimatedEnergySun > r.FeeCapSun-r.EnergyLimitSun {
				return settlementPrices{}, invalid
			}
			net, _ := budget.Sub(decimal.New(r.FeeCapSun, -6).Mul(trx)).Shift(6).QuoRem(token, 0)
			if !net.Equal(decimal.NewFromInt(r.NetTokenAtoms)) {
				return settlementPrices{}, invalid
			}
			rates.token = token
			return rates, nil
		}
		// The encoded bandwidth can jump at a protobuf length boundary, leaving some sun unused.
		if r.NetSun <= 0 || r.NetTokenAtoms != 0 || decimal.New(r.NetSun, -6).Add(decimal.New(r.FeeCapSun, -6)).Mul(trx).GreaterThan(budget) {
			return rates, invalid
		}
		return rates, nil
	}
	if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		eth, err := decimal.NewFromString(r.UsdPerEth)
		if err != nil || !eth.IsPositive() || !r.FeeCapWei.IsPositive() || r.UsedFeeWei.IsNegative() || r.UsedFeeWei.GreaterThan(r.FeeCapWei) {
			return rates, invalid
		}
		budget := settlementRemaining(r).Add(r.UsedFeeWei.Shift(-18).Mul(eth).Truncate(2))
		if r.AssetId == baseusdc.AssetID {
			token, e := decimal.NewFromString(r.UsdPerToken)
			if e != nil || !token.IsPositive() || !r.NetWei.IsZero() || r.NetTokenAtoms <= 0 ||
				r.FirstReceiptFeeWei.IsNegative() || r.FirstReceiptFeeWei.GreaterThan(r.FeeCapWei) {
				return rates, invalid
			}
			// The first-receipt premium is already included in the network fee.
			net, _ := budget.Sub(r.FeeCapWei.Shift(-18).Mul(eth)).Shift(6).QuoRem(token, 0)
			if !net.Equal(decimal.NewFromInt(r.NetTokenAtoms)) {
				return rates, invalid
			}
			rates.token = token
		} else {
			gross, _ := budget.Shift(18).QuoRem(eth, 0)
			if !r.NetWei.IsPositive() || r.NetTokenAtoms != 0 || !gross.Equal(r.NetWei.Add(r.FeeCapWei)) {
				return rates, invalid
			}
		}
		rates.eth = eth
		return rates, nil
	}
	sol, err := decimal.NewFromString(r.UsdPerSol)
	if err != nil || !sol.IsPositive() || r.FeeCapLamports <= 0 || r.UsedFeeLamports > r.FeeCapLamports || r.FundingCapLamports < 0 {
		return rates, invalid
	}
	rates.sol = sol
	// Failed attempts posted against this quote still count toward its original USD budget.
	budget := settlementRemaining(r).Add(settlementValue(r.UsedFeeLamports, sol))
	switch SettlementPolicy(r.AssetId) {
	case SolSettlementGasPolicy:
		gross, _ := budget.Shift(9).QuoRem(sol, 0)
		if r.NetLamports <= 0 || r.NetTokenAtoms != 0 || r.FundingCapLamports != 0 || !gross.Equal(decimal.NewFromInt(r.NetLamports).Add(decimal.NewFromInt(r.FeeCapLamports))) {
			return rates, invalid
		}
	case USDCSettlementGasPolicy, TestUSDTSettlementGasPolicy:
		token, e := decimal.NewFromString(r.UsdPerToken)
		if e != nil || !token.IsPositive() || r.NetTokenAtoms <= 0 || r.NetLamports != 0 {
			return rates, invalid
		}
		caps := decimal.New(r.FeeCapLamports, -9).Add(decimal.New(r.FundingCapLamports, -9)).Mul(sol)
		net, _ := budget.Sub(caps).Shift(6).QuoRem(token, 0)
		if !net.Equal(decimal.NewFromInt(r.NetTokenAtoms)) {
			return rates, invalid
		}
		rates.token = token
	default:
		return rates, invalid
	}
	return rates, nil
}
