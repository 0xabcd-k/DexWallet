package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

// Read-only estimates have no quote ID. Executable quotes also bind both rates and both budgets.
type MerchantTokenRefundPreview struct {
	BalanceUSD                                              string
	ExecutionEnabled                                        bool
	QuoteIdx, EstimatedDebitUSD, ShortfallUSD, AvailableUSD string
	PrincipalUSD, FeeCapUSD, FundingCapUSD                  string
	OrderNo, PaymentIdx, WalletHint, AssetID                string
	PaidToken, OriginalFeeToken, PrincipalToken             string
	OriginalUSDPerToken, RefundUSDPerToken, RefundUSDPerSOL string
	PrincipalValueUSD, NetworkFeeSOL, NetworkFeeUSD         string
	FundingSOL, FundingUSD                                  string
	ExpiresAt                                               int64
}

func (v solanaRefundEstimate) tokenEstimate() MerchantTokenRefundPreview {
	q, quote := v.source.Snapshot, v.quote
	wallet := q.WalletAddress
	fee, funding := decimal.New(quote.Fee, -9), decimal.New(quote.Funding, -9)
	return MerchantTokenRefundPreview{
		BalanceUSD: q.CombinedBalanceUSD, OrderNo: v.order.OrderNo, PaymentIdx: v.paymentIdx, WalletHint: wallet[:5] + "…" + wallet[len(wallet)-5:], AssetID: q.AssetID,
		PaidToken: q.PayQuantity, OriginalFeeToken: v.payment.FeeQuantity.String(), PrincipalToken: v.payment.Principal.String(),
		OriginalUSDPerToken: q.USDPerCoin, RefundUSDPerToken: quote.AssetRate.String(), RefundUSDPerSOL: quote.Rate.String(),
		PrincipalValueUSD: v.payment.Principal.Mul(quote.AssetRate).String(),
		NetworkFeeSOL:     fee.String(), NetworkFeeUSD: fee.Mul(quote.Rate).String(),
		FundingSOL: funding.String(), FundingUSD: funding.Mul(quote.Rate).String(), ExpiresAt: quote.Expires.UnixMilli(),
	}
}

func (s *Service) PreviewMerchantUSDCRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantTokenRefundPreview, error) {
	return s.previewMerchantTokenRefund(ctx, chain, no, chainassets.SolanaDevnetUSDC)
}

func (s *Service) PreviewMerchantTestUSDTRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantTokenRefundPreview, error) {
	return s.previewMerchantTokenRefund(ctx, chain, no, chain.MerchantTestUSDTAssetID())
}

func (s *Service) previewMerchantTokenRefund(ctx context.Context, chain *chainassets.Service, no, asset string) (MerchantTokenRefundPreview, error) {
	v, err := s.estimateSolanaRefund(ctx, chain, no, asset)
	if err != nil {
		return MerchantTokenRefundPreview{}, err
	}
	terms := v.tokenEstimate()
	terms.ExecutionEnabled = s.solRefundEnabled(asset, v.order.CombinedAttemptId.Valid)
	// Only a pure test USDT estimate omits the proposed merchant debit.
	if !v.order.CombinedAttemptId.Valid && !terms.ExecutionEnabled {
		return terms, nil
	}
	idx, total, short, err := s.saveSolanaRefundQuote(ctx, v)
	if err != nil {
		return MerchantTokenRefundPreview{}, err
	}
	terms.QuoteIdx = idx
	terms.EstimatedDebitUSD, terms.ShortfallUSD, terms.AvailableUSD = total.StringFixed(2), short.StringFixed(2), v.available.StringFixed(2)
	terms.PrincipalUSD = v.payment.Principal.Mul(v.quote.AssetRate).Truncate(2).StringFixed(2)
	terms.FeeCapUSD, terms.FundingCapUSD = v.quote.USD.StringFixed(2), v.quote.FundingUSD.StringFixed(2)
	return terms, nil
}
