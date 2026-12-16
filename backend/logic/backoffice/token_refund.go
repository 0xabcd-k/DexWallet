package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

// An estimate has no refund identity and cannot reserve merchant funds.
type MerchantTokenRefundEstimate struct {
	OrderNo, PaymentIdx, WalletHint, AssetID                string
	PaidToken, OriginalFeeToken, PrincipalToken             string
	OriginalUSDPerToken, RefundUSDPerToken, RefundUSDPerSOL string
	PrincipalValueUSD, NetworkFeeSOL, NetworkFeeUSD         string
	FundingSOL, FundingUSD                                  string
	ExpiresAt                                               int64
}

func (v solanaRefundEstimate) tokenEstimate() MerchantTokenRefundEstimate {
	q, quote := v.source.Snapshot, v.quote
	wallet := q.WalletAddress
	fee, funding := decimal.New(quote.Fee, -9), decimal.New(quote.Funding, -9)
	return MerchantTokenRefundEstimate{
		OrderNo: v.order.OrderNo, PaymentIdx: v.paymentIdx, WalletHint: wallet[:5] + "…" + wallet[len(wallet)-5:], AssetID: q.AssetID,
		PaidToken: q.PayQuantity, OriginalFeeToken: v.payment.FeeQuantity.String(), PrincipalToken: v.payment.Principal.String(),
		OriginalUSDPerToken: q.USDPerCoin, RefundUSDPerToken: quote.AssetRate.String(), RefundUSDPerSOL: quote.Rate.String(),
		PrincipalValueUSD: v.payment.Principal.Mul(quote.AssetRate).String(),
		NetworkFeeSOL:     fee.String(), NetworkFeeUSD: fee.Mul(quote.Rate).String(),
		FundingSOL: funding.String(), FundingUSD: funding.Mul(quote.Rate).String(), ExpiresAt: quote.Expires.UnixMilli(),
	}
}

func (s *Service) PreviewMerchantTestUSDTRefund(ctx context.Context, chain *chainassets.Service, no string) (MerchantTokenRefundEstimate, error) {
	v, err := s.estimateSolanaRefund(ctx, chain, no, chain.MerchantTestUSDTAssetID())
	if err != nil {
		return MerchantTokenRefundEstimate{}, err
	}
	return v.tokenEstimate(), nil
}
