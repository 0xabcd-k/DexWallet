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
	ExpiresAt                                                               int64
}

func (s *Service) PreviewMerchantTON(ctx context.Context, payer int64, order string, usd decimal.Decimal, address string, orderExpiry time.Time) (MerchantTONPreview, error) {
	var empty MerchantTONPreview
	if !s.SupportsMerchantTONPreview() || order == "" || !orderExpiry.After(time.Now()) {
		return empty, badTarget("unavailable TON merchant order")
	}
	q, err := s.previewTONDeposit(ctx, payer, TONTestnetNative, depositAmount{usd: usd.String(), merchantOrder: order}, address, time.Now)
	if err != nil {
		return empty, err
	}
	expires := min(q.ExpiresAt, orderExpiry.UnixMilli())
	if time.Now().UnixMilli() >= expires {
		return empty, badTarget("expired TON merchant order")
	}
	price := decimal.RequireFromString(q.USDPerCoin)
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, price, int32(q.PayDecimals))
	return MerchantTONPreview{
		OrderIdx: order, WalletAddress: address, AmountUSD: q.TargetUSD, USDPerTON: q.USDPerCoin,
		PrincipalTON: principal.String(), SimulatedGasTON: q.TON.SimulatedGas, GasBudgetTON: q.EstimatedGas,
		TotalTON: q.PayQuantity, FailureBudgetUSD: q.TONFailureFeeCapUSD, ExpiresAt: expires,
	}, nil
}
