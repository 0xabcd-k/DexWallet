package chainassets

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

func tonMerchantComment(order string) (*cell.Cell, error) {
	return wallet.CreateCommentCell("dexwallet:merchant:" + order)
}

func (s *Service) SupportsMerchantTONPreview() bool {
	return s != nil && s.quotes.ton[TONTestnetNative] != nil
}

func (s *Service) SupportsMerchantTONExecution() bool {
	return s.SupportsMerchantTONPreview() && s.quotes.tonExecution[TONTestnetNative]
}

type MerchantTONPreview struct {
	OrderIdx, WalletAddress, AmountUSD, USDPerTON                           string
	PrincipalTON, SimulatedGasTON, GasBudgetTON, TotalTON, FailureBudgetUSD string
	ChangeBudgetTON, ChangeBudgetUSD                                        string
	Execution                                                               *DepositPreview `json:",omitempty"`
	ExpiresAt                                                               int64
}

func (s *Service) PreviewMerchantTON(ctx context.Context, payer int64, order string, usd decimal.Decimal, address string, orderExpiry time.Time, includeChange bool) (MerchantTONPreview, error) {
	var empty MerchantTONPreview
	if !s.SupportsMerchantTONPreview() || order == "" || !orderExpiry.After(time.Now()) {
		return empty, badTarget("unavailable TON merchant order")
	}
	var change *tonMerchantChange
	if includeChange {
		change = new(tonMerchantChange)
	}
	q, err := s.previewTONDepositWithChange(ctx, payer, TONTestnetNative, depositAmount{usd: usd.String(), merchantOrder: order}, address, time.Now, change)
	if err != nil {
		return empty, err
	}
	expires := min(q.ExpiresAt, orderExpiry.UnixMilli())
	if time.Now().UnixMilli() >= expires {
		return empty, badTarget("expired TON merchant order")
	}
	price := decimal.RequireFromString(q.USDPerCoin)
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, price, int32(q.PayDecimals))
	result := MerchantTONPreview{
		OrderIdx: order, WalletAddress: address, AmountUSD: q.TargetUSD, USDPerTON: q.USDPerCoin,
		PrincipalTON: principal.String(), SimulatedGasTON: q.TON.SimulatedGas, GasBudgetTON: q.EstimatedGas,
		TotalTON: q.PayQuantity, FailureBudgetUSD: q.TONFailureFeeCapUSD, ExpiresAt: expires,
	}
	if change != nil {
		result.ChangeBudgetTON = change.budget.String()
		result.ChangeBudgetUSD = change.budget.Mul(price).Truncate(2).StringFixed(2)
		if s.quotes.tonExecution[TONTestnetNative] {
			q.ExpiresAt, q.MaxGas, q.MerchantOrderIdx = expires, q.EstimatedGas, order
			q.MerchantReviewDelayMS = s.quotes.merchantReviewDelayMS[q.AssetID]
			q.TONChangeBudget, q.TONChangeCapUSD = result.ChangeBudgetTON, result.ChangeBudgetUSD
			result.Execution = &q
		}
	}
	return result, nil
}

// MerchantTONUSDTPreview carries a fixed order's estimate and optional W5 terms.
type MerchantTONUSDTPreview struct {
	Execution                                                        *DepositPreview `json:",omitempty"`
	OrderIdx, WalletAddress, AmountUSD, USDPerUSDT, USDPerTON        string
	PlatformWallet, EmulatedMessageHash                              string
	PrincipalUSDT, FeeBudgetUSDT, TotalUSDT                          string
	SimulatedGasTON, GasBudgetTON, WalletPaidTON, PlatformReserveTON string
	ChangeNetworkTON, ChangeNetworkUSD, ChangeReserveTON             string
	ExpiresAt                                                        int64
}

func (s *Service) SupportsMerchantTONUSDTExecution() bool {
	return s != nil && s.quotes.tonMerchantUSDTExecution
}

func (s *Service) SupportsCombinedTONExecution(asset string) bool {
	switch asset {
	case TONTestnetNative:
		return s.SupportsMerchantTONExecution()
	case TONDepositTestUSDT:
		return s != nil && s.quotes.tonCombinedUSDTExecution
	default:
		return false
	}
}

func (s *Service) SupportsMerchantTONUSDTPreview() bool {
	return s != nil && s.quotes.ton[TONDepositTestUSDT] != nil
}

func (s *Service) PreviewMerchantTONUSDT(ctx context.Context, payer int64, order string, usd decimal.Decimal, address string, orderExpiry time.Time, includeChange bool) (MerchantTONUSDTPreview, error) {
	var empty MerchantTONUSDTPreview
	if !s.SupportsMerchantTONUSDTPreview() || order == "" || !orderExpiry.After(time.Now()) {
		return empty, badTarget("unavailable TON merchant USDT order")
	}
	var change *tonMerchantChange
	if includeChange {
		change = new(tonMerchantChange)
	}
	q, err := s.previewTONDepositWithChange(ctx, payer, TONDepositTestUSDT, depositAmount{usd: usd.String(), merchantOrder: order}, address, time.Now, change)
	if err != nil {
		return empty, err
	}
	expires := min(q.ExpiresAt, orderExpiry.UnixMilli())
	if time.Now().UnixMilli() >= expires {
		return empty, badTarget("expired TON merchant USDT order")
	}
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, decimal.RequireFromString(q.USDPerCoin), int32(q.PayDecimals))
	total := decimal.RequireFromString(q.PayQuantity)
	result := MerchantTONUSDTPreview{
		OrderIdx: order, WalletAddress: address, AmountUSD: q.TargetUSD, USDPerUSDT: q.USDPerCoin, USDPerTON: q.GasUSDPerCoin,
		PlatformWallet: q.Recipient, EmulatedMessageHash: q.EmulatedMessageHash,
		PrincipalUSDT: principal.String(), SimulatedGasTON: q.TON.SimulatedGas, GasBudgetTON: q.EstimatedGas,
		WalletPaidTON: q.EstimatedSenderPaidGas, PlatformReserveTON: q.AccountFunding,
		FeeBudgetUSDT: total.Sub(principal).String(), TotalUSDT: q.PayQuantity, ExpiresAt: expires,
	}
	if change != nil {
		result.ChangeNetworkTON = change.network.String()
		result.ChangeNetworkUSD = change.network.Mul(decimal.RequireFromString(q.GasUSDPerCoin)).String()
		result.ChangeReserveTON = change.reserve.String()
		if s.SupportsMerchantTONUSDTExecution() {
			q.ExpiresAt, q.MaxGas, q.MerchantOrderIdx = expires, q.EstimatedGas, order
			q.MerchantReviewDelayMS = s.quotes.merchantReviewDelayMS[q.AssetID]
			q.TONChangeBudget, q.TONChangeReserve = change.network.Add(change.reserve).String(), change.reserve.String()
			result.Execution = &q
		}
	}
	return result, nil
}

// Match the received Jettons to the original principal and fee budget before
// recovering network costs in USDT. The receiving platform's reserve is separate.
func (q DepositPreview) MerchantJettonSettlement(receivedAtoms string, totalNano, storageNano, walletPaidNano int64) (chargedUSD, changeUSDT decimal.Decimal, err error) {
	if q.AssetID != TONDepositTestUSDT || q.MerchantOrderIdx == "" || q.PayDecimals != tonJettonDecimals || q.Beneficiary != nil || storageNano < 0 || walletPaidNano < 0 || totalNano < storageNano || totalNano-storageNano < walletPaidNano {
		return decimal.Zero, decimal.Zero, errors.New("invalid merchant Jetton settlement terms")
	}
	principal, fee, err := q.merchantJettonAmounts()
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	price := decimal.RequireFromString(q.USDPerCoin)
	native := decimal.RequireFromString(q.GasUSDPerCoin)
	budget := decimal.RequireFromString(q.EstimatedGas)
	original := principal.Add(fee)
	if !original.Equal(decimal.RequireFromString(q.PayQuantity)) || original.Shift(tonJettonDecimals).String() != receivedAtoms {
		return decimal.Zero, decimal.Zero, errors.New("received Jettons differ from original merchant payment")
	}
	allowed := decimal.Min(budget, decimal.New(totalNano-storageNano, -9))
	unpaid := decimal.Max(decimal.Zero, allowed.Sub(decimal.New(walletPaidNano, -9)))
	_, used := merchantCoinAmounts(decimal.Zero, unpaid.Mul(native), price, tonJettonDecimals)
	used = decimal.Min(fee, used)
	return used.Mul(price), fee.Sub(used), nil
}

func (q DepositPreview) merchantJettonAmounts() (principal, fee decimal.Decimal, err error) {
	if _, err := q.TONFailureBudget(); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	price, err := decimal.NewFromString(q.USDPerCoin)
	if err != nil || !price.IsPositive() {
		return decimal.Zero, decimal.Zero, errors.New("invalid merchant USDT rate")
	}
	unpaid := decimal.RequireFromString(q.EstimatedGas).Sub(decimal.RequireFromString(q.EstimatedSenderPaidGas))
	principal, fee = merchantCoinAmounts(decimal.RequireFromString(q.TargetUSD), unpaid.Mul(decimal.RequireFromString(q.GasUSDPerCoin)), price, tonJettonDecimals)
	return principal, fee, nil
}
