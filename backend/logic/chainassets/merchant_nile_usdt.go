package chainassets

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

type MerchantNileUSDTPreview struct {
	PrincipalUSDT decimal.Decimal
	USDPerUSDT    decimal.Decimal
	USDPerTRX     decimal.Decimal
	Cost          NileUSDTTransferCost
	ExpiresAt     time.Time
}

func (s *Service) SupportsMerchantNileUSDTPreview() bool {
	return s != nil && s.quotes.tron[NileWithdrawalUSDT] != nil && s.NileUSDTContract() == NileDepositUSDTContract
}

func (s *Service) PreviewMerchantNileUSDT(ctx context.Context, payer int64, wallet string, usd decimal.Decimal, orderExpiry time.Time) (MerchantNileUSDTPreview, error) {
	var empty MerchantNileUSDTPreview
	if !s.SupportsMerchantNileUSDTPreview() || !usd.IsPositive() || !usd.Equal(usd.Truncate(2)) {
		return empty, badTarget("invalid Nile USDT merchant preview")
	}
	if s.limiter == nil {
		return empty, nileEstimateUnavailable("Nile quote limiter not configured")
	}
	if err := s.limiter.Allow(ctx, payer); err != nil {
		return empty, err
	}
	prices, err := s.depositPrices(ctx, NileWithdrawalUSDT, time.Now())
	if err != nil {
		return empty, err
	}
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, prices.pay, 6)
	route := s.quotes.tron[NileWithdrawalUSDT]
	cost, err := s.nileUSDTTransferCost(ctx, wallet, route.recipient, principal.Shift(6).String(), nileUSDTFeeLimitSun, nil, nileMerchantPayment)
	if err != nil {
		return empty, err
	}
	until := nileUSDTExpiry(cost, prices)
	if orderExpiry.Before(until) {
		until = orderExpiry
	}
	if !time.Now().Before(until) {
		return empty, nileEstimateUnavailable("Nile merchant USDT preview expired")
	}
	return MerchantNileUSDTPreview{PrincipalUSDT: principal, USDPerUSDT: prices.pay, USDPerTRX: prices.native, Cost: cost, ExpiresAt: until}, nil
}
