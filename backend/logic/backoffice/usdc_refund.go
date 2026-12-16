package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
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
	terms := v.tokenEstimate()
	idx, total, short, err := s.saveSolanaRefundQuote(ctx, v)
	if err != nil {
		return MerchantUSDCRefundPreview{}, err
	}
	return MerchantUSDCRefundPreview{
		QuoteIdx: idx, EstimatedDebitUSD: total.StringFixed(2), ShortfallUSD: short.StringFixed(2), OrderNo: terms.OrderNo, PaymentIdx: terms.PaymentIdx, WalletHint: terms.WalletHint,
		PaidUSDC: terms.PaidToken, OriginalFeeUSDC: terms.OriginalFeeToken, PrincipalUSDC: terms.PrincipalToken,
		OriginalUSDPerUSDC: terms.OriginalUSDPerToken, RefundUSDPerUSDC: terms.RefundUSDPerToken, RefundUSDPerSOL: terms.RefundUSDPerSOL,
		PrincipalValueUSD: terms.PrincipalValueUSD, PrincipalUSD: v.payment.Principal.Mul(v.quote.AssetRate).Truncate(2).StringFixed(2),
		NetworkFeeSOL: terms.NetworkFeeSOL, NetworkFeeUSD: terms.NetworkFeeUSD, FeeCapUSD: v.quote.USD.StringFixed(2),
		FundingSOL: terms.FundingSOL, FundingUSD: terms.FundingUSD, FundingCapUSD: v.quote.FundingUSD.StringFixed(2),
		AvailableUSD: v.available.StringFixed(2), ExpiresAt: terms.ExpiresAt,
	}, nil
}
