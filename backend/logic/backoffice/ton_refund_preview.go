package backoffice

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func (s *Service) MerchantTONRefundAsset(ctx context.Context, chain *chainassets.Service, order model.MerchantOrder) (string, error) {
	if !s.RefundsEnabled() || !deposit.IsTONPayment(order) {
		return "", nil
	}
	var asset string
	err := s.store.conn.QueryRowCtx(ctx, &asset, `SELECT CASE
 WHEN g.change_due_nano IS NOT NULL AND g.change_due_usdt IS NULL AND d.jetton_payment_key IS NULL THEN ?
 WHEN g.change_due_usdt IS NOT NULL AND g.change_due_nano IS NULL AND d.jetton_payment_key IS NOT NULL THEN ?
 ELSE '' END FROM merchant_ton_fee_quote g JOIN ton_deposit_order d USING(quote_idx)
 WHERE g.order_id=? AND g.quote_idx=? AND g.accepted_at IS NOT NULL AND g.return_event_id IS NULL
 AND ((? IS NULL AND g.principal_hold_id IS NULL AND g.combined_balance_usd=0)
   OR (g.id=? AND g.principal_hold_id IS NOT NULL AND g.combined_balance_usd>0))
 AND d.state=? AND d.execution_failed=0 AND d.credit_voucher_id IS NOT NULL`, chainassets.TONTestnetNative, chainassets.TONDepositTestUSDT, order.Id, order.TonQuoteIdx.String, order.CombinedTonId, order.CombinedTonId, deposit.TonCredited)
	if errors.Is(err, sqlx.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if (asset == chainassets.TONTestnetNative && chain.SupportsMerchantTONPreview()) ||
		(asset == chainassets.TONDepositTestUSDT && chain.SupportsMerchantTONUSDTPreview()) {
		return asset, nil
	}
	return "", nil
}

type tonRefundOrder struct {
	order                  model.MerchantOrder
	previousID             int64
	paymentIdx, walletHint string
	source                 deposit.MerchantTONRefundSource
}

func (s *Service) tonRefundForPreview(ctx context.Context, no, asset string) (tonRefundOrder, error) {
	var empty tonRefundOrder
	order, err := s.refundOrder(ctx, no)
	if err != nil {
		return empty, err
	}
	last, err := s.LatestTONRefund(ctx, order.Id)
	if err != nil {
		return empty, err
	}
	if last.Id != 0 && last.State != RefundRejected {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	orderIdx, err := s.Idx(OrderRealm, order.Id)
	if err != nil {
		return empty, err
	}
	paymentIdx, err := s.Idx(PaymentRealm, order.Id)
	if err != nil {
		return empty, err
	}
	source, err := deposit.ReadMerchantTONRefundSource(ctx, s.store.conn, order, orderIdx, asset)
	if err != nil {
		return empty, err
	}
	wallet := source.Snapshot.WalletAddress
	return tonRefundOrder{order: order, previousID: last.Id, paymentIdx: paymentIdx, walletHint: wallet[:6] + "…" + wallet[len(wallet)-4:], source: source}, nil
}

type TONRefundEstimator interface {
	SupportsMerchantTONPreview() bool
	EstimateMerchantTONRefund(context.Context, int64, chainassets.DepositPreview) (chainassets.TONRefundEstimate, error)
}

type MerchantTONRefundPreview struct {
	BalanceUSD string
	MerchantRefundFunding
	ExecutionEnabled                                                                       bool
	OrderNo, PaymentIdx, WalletHint                                                        string
	PaidTON, OriginalFeeTON, ChangeTON, PrincipalTON, OriginalUSDPerTON, PrincipalValueUSD string
	Estimate                                                                               chainassets.TONRefundEstimate
}

// A preview is not a grant. It never reserves merchant funds or creates a payout.
func (s *Service) PreviewMerchantTONRefund(ctx context.Context, chain TONRefundEstimator, no string) (MerchantTONRefundPreview, error) {
	var empty MerchantTONRefundPreview
	if !s.RefundsEnabled() || !chain.SupportsMerchantTONPreview() {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	original, err := s.tonRefundForPreview(ctx, no, chainassets.TONTestnetNative)
	if err != nil {
		return empty, err
	}
	order, source := original.order, original.source
	q := source.Snapshot
	estimate, err := chain.EstimateMerchantTONRefund(ctx, order.MerchantId, q)
	if err != nil {
		return empty, err
	}
	available, err := s.merchantRefundAvailable(ctx, order.MerchantId)
	if err != nil {
		return empty, err
	}
	principal := source.Principal.Mul(estimate.Rate).Truncate(2)
	capNano := estimate.Cap.Shift(9).BigInt()
	if !capNano.IsInt64() || capNano.Sign() <= 0 || !source.Principal.Shift(9).BigInt().IsInt64() {
		return empty, errors.New("TON refund amount exceeds supported range")
	}
	fee := tonRefundFeeUSD(capNano.Int64(), 0, estimate.Rate)
	total := source.BalanceUSD.Add(principal).Add(fee)
	v := MerchantTONRefundPreview{
		ExecutionEnabled: s.tonRefunds, MerchantRefundFunding: MerchantRefundFunding{PrincipalUSD: principal.StringFixed(2), FeeBudgetUSD: fee.StringFixed(2),
			EstimatedDebitUSD: total.StringFixed(2), AvailableUSD: available.StringFixed(2), ShortfallUSD: decimal.Max(decimal.Zero, total.Sub(available)).StringFixed(2)},
		OrderNo: order.OrderNo, PaymentIdx: original.paymentIdx, WalletHint: original.walletHint,
		PaidTON: q.PayQuantity, OriginalFeeTON: source.Charged.String(), ChangeTON: source.Change.String(), PrincipalTON: source.Principal.String(),
		OriginalUSDPerTON: q.USDPerCoin, PrincipalValueUSD: source.Principal.Mul(estimate.Rate).String(), Estimate: estimate,
	}
	if order.CombinedTonId.Valid {
		v.BalanceUSD = source.BalanceUSD.StringFixed(2)
		v.ExecutionEnabled = s.combinedTONRefunds
	}
	if !v.ExecutionEnabled || !principal.IsPositive() || total.GreaterThan(available) {
		return v, nil
	}
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_ton_refund
 (order_id,combined_ton_id,balance_usd,previous_id,state,payment_hash,sender,recipient,principal_nano,usd_per_ton,principal_usd,original_cap_nano,fee_cap_nano,fee_cap_usd,expires_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, order.Id, order.CombinedTonId, source.BalanceUSD, original.previousID, TONRefundQuoted, source.PaymentHash, source.Sender, source.Recipient, source.Principal.Shift(9).IntPart(), estimate.Rate.String(), principal, capNano.Int64(), capNano.Int64(), fee, time.UnixMilli(estimate.ExpiresAt).UTC())
	if err != nil {
		return empty, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return empty, err
	}
	v.QuoteIdx, err = s.Idx(TONRefundRealm, id)
	return v, err
}

type TONUSDTRefundEstimator interface {
	SupportsMerchantTONUSDTPreview() bool
	EstimateMerchantTONUSDTRefund(context.Context, int64, chainassets.DepositPreview) (chainassets.TONUSDTRefundEstimate, error)
}

type MerchantTONUSDTRefundPreview struct {
	BalanceUSD                                                                           string
	ExecutionEnabled                                                                     bool
	QuoteIdx, PrincipalUSD, FeeBudgetUSD, MaxDebitUSD, MaxShortfallUSD                   string
	OrderNo, PaymentIdx, WalletHint                                                      string
	PaidUSDT, OriginalFeeUSDT, WalletPaidTON, ChangeUSDT, PrincipalUSDT                  string
	OriginalUSDPerUSDT, PrincipalValueUSD, EstimatedDebitUSD, AvailableUSD, ShortfallUSD string
	Estimate                                                                             chainassets.TONUSDTRefundEstimate
}

// The USDT price fixes the merchandise value. Network and funding limits
// are separate TON amounts, converted to USD once at the same locked rate.
func (s *Service) PreviewMerchantTONUSDTRefund(ctx context.Context, chain TONUSDTRefundEstimator, no string) (MerchantTONUSDTRefundPreview, error) {
	var empty MerchantTONUSDTRefundPreview
	if !s.RefundsEnabled() || !chain.SupportsMerchantTONUSDTPreview() {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	original, err := s.tonRefundForPreview(ctx, no, chainassets.TONDepositTestUSDT)
	if err != nil {
		return empty, err
	}
	merchantID, source := original.order.MerchantId, original.source
	q := source.Snapshot
	estimate, err := chain.EstimateMerchantTONUSDTRefund(ctx, merchantID, q)
	if err != nil {
		return empty, err
	}
	available, err := s.merchantRefundAvailable(ctx, merchantID)
	if err != nil {
		return empty, err
	}
	principal := source.Principal.Mul(estimate.USDPerUSDT)
	expense := estimate.NetworkFee.Add(estimate.AccountFunding).Mul(estimate.USDPerTON)
	debit := source.BalanceUSD.Add(principal.Truncate(2)).Add(expense.Truncate(2))
	v := MerchantTONUSDTRefundPreview{ExecutionEnabled: s.tonUSDTRefunds,
		OrderNo: original.order.OrderNo, PaymentIdx: original.paymentIdx, WalletHint: original.walletHint,
		PaidUSDT: q.PayQuantity, OriginalFeeUSDT: source.Charged.String(), WalletPaidTON: source.WalletPaidTON.String(), ChangeUSDT: source.Change.String(), PrincipalUSDT: source.Principal.String(),
		OriginalUSDPerUSDT: q.USDPerCoin, PrincipalValueUSD: principal.String(), EstimatedDebitUSD: debit.StringFixed(2), AvailableUSD: available.StringFixed(2), ShortfallUSD: decimal.Max(decimal.Zero, debit.Sub(available)).StringFixed(2), Estimate: estimate,
	}
	if original.order.CombinedTonId.Valid {
		v.BalanceUSD = source.BalanceUSD.StringFixed(2)
		v.ExecutionEnabled = s.combinedTONUSDTRefunds
	} else if !v.ExecutionEnabled {
		return v, nil
	}
	atoms, gas, funding := source.Principal.Shift(6).BigInt(), estimate.NetworkCap.Shift(9).BigInt(), estimate.FundingCap.Shift(9).BigInt()
	if !atoms.IsInt64() || !gas.IsInt64() || !funding.IsInt64() || gas.Sign() <= 0 || funding.Sign() < 0 || estimate.NetworkCap.LessThan(estimate.NetworkFee) || estimate.FundingCap.LessThan(estimate.AccountFunding) {
		return empty, errors.New("invalid TON USDT authorization limits")
	}
	value := principal.Truncate(2)
	fee := tonRefundFeeUSD(gas.Int64(), funding.Int64(), estimate.USDPerTON)
	maximum := source.BalanceUSD.Add(value).Add(fee)
	v.PrincipalUSD, v.FeeBudgetUSD, v.MaxDebitUSD, v.MaxShortfallUSD = value.StringFixed(2), fee.StringFixed(2), maximum.StringFixed(2), decimal.Max(decimal.Zero, maximum.Sub(available)).StringFixed(2)
	if !v.ExecutionEnabled || !value.IsPositive() || maximum.GreaterThan(available) {
		return v, nil
	}
	res, err := s.store.conn.ExecCtx(ctx, `INSERT INTO merchant_ton_refund
 (order_id,combined_ton_id,balance_usd,previous_id,state,payment_hash,sender,recipient,principal_nano,principal_usdt_atoms,usd_per_usdt,usd_per_ton,principal_usd,original_cap_nano,fee_cap_nano,original_funding_nano,funding_cap_nano,fee_cap_usd,expires_at)
 VALUES(?,?,?,?,?,?,?,?,0,?,?,?,?,?,?,?,?,?,?)`, original.order.Id, original.order.CombinedTonId, source.BalanceUSD, original.previousID, TONRefundQuoted, source.PaymentHash, source.Sender, source.Recipient, atoms.Int64(), estimate.USDPerUSDT.String(), estimate.USDPerTON.String(), value, gas.Int64(), gas.Int64(), funding.Int64(), funding.Int64(), fee, time.UnixMilli(estimate.ExpiresAt).UTC())
	if err != nil {
		return empty, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return empty, err
	}
	v.QuoteIdx, err = s.Idx(TONRefundRealm, id)
	return v, err
}
