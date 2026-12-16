package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

// Keep the exact values alongside the
// cent amounts so even sub-cent network fees remain visible.
type MerchantUSDCRefundPreview struct {
	QuoteIdx, EstimatedDebitUSD, ShortfallUSD             string
	OrderNo, PaymentIdx, WalletHint                       string
	PaidUSDC, OriginalFeeUSDC, PrincipalUSDC              string
	OriginalUSDPerUSDC, RefundUSDPerUSDC, RefundUSDPerSOL string
	PrincipalValueUSD, PrincipalUSD                       string
	NetworkFeeSOL, NetworkFeeUSD, FeeCapUSD               string
	FundingSOL, FundingUSD, FundingCapUSD, AvailableUSD   string
	ExpiresAt                                             int64
}

func (s *Service) PreviewMerchantUSDCRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantUSDCRefundPreview, error) {
	v, err := s.estimateSolanaRefund(ctx, chain, no, chainassets.SolanaDevnetUSDC)
	if err != nil {
		return MerchantUSDCRefundPreview{}, err
	}
	q, quote := v.source.Snapshot, v.quote
	wallet := q.WalletAddress
	principal := v.payment.Principal.Mul(quote.AssetRate)
	fee, funding := decimal.New(quote.Fee, -9), decimal.New(quote.Funding, -9)
	idx, total, short, err := s.saveSolanaRefundQuote(ctx, v)
	if err != nil {
		return MerchantUSDCRefundPreview{}, err
	}
	return MerchantUSDCRefundPreview{
		QuoteIdx: idx, EstimatedDebitUSD: total.StringFixed(2), ShortfallUSD: short.StringFixed(2), OrderNo: v.order.OrderNo, PaymentIdx: v.paymentIdx, WalletHint: wallet[:5] + "…" + wallet[len(wallet)-5:],
		PaidUSDC: q.PayQuantity, OriginalFeeUSDC: v.payment.FeeQuantity.String(), PrincipalUSDC: v.payment.Principal.String(),
		OriginalUSDPerUSDC: q.USDPerCoin, RefundUSDPerUSDC: quote.AssetRate.String(), RefundUSDPerSOL: quote.Rate.String(),
		PrincipalValueUSD: principal.String(), PrincipalUSD: principal.Truncate(2).StringFixed(2),
		NetworkFeeSOL: fee.String(), NetworkFeeUSD: fee.Mul(quote.Rate).String(), FeeCapUSD: quote.USD.StringFixed(2),
		FundingSOL: funding.String(), FundingUSD: funding.Mul(quote.Rate).String(), FundingCapUSD: quote.FundingUSD.StringFixed(2),
		AvailableUSD: v.available.StringFixed(2), ExpiresAt: quote.Expires.UnixMilli(),
	}, nil
}
