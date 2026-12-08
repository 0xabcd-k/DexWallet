package chainassets

import (
	"context"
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
			q.TONChangeBudget, q.TONChangeCapUSD = result.ChangeBudgetTON, result.ChangeBudgetUSD
			result.Execution = &q
		}
	}
	return result, nil
}

// MerchantTONUSDTPreview contains only a fixed order's indicative transfer and costs.
type MerchantTONUSDTPreview struct {
	OrderIdx, WalletAddress, AmountUSD, USDPerUSDT, USDPerTON        string
	PlatformWallet, EmulatedMessageHash                              string
	PrincipalUSDT, FeeBudgetUSDT, TotalUSDT                          string
	SimulatedGasTON, GasBudgetTON, WalletPaidTON, PlatformReserveTON string
	ChangeNetworkTON, ChangeNetworkUSD, ChangeReserveTON             string
	ExpiresAt                                                        int64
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
	}
	return result, nil
}
