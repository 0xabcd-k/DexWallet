package chainassets

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

type MerchantNileTRXPreview struct {
	USDPerTRX               decimal.Decimal
	PrincipalTRX            decimal.Decimal
	EstimatedBurnTRX        decimal.Decimal
	BurnWithoutBandwidthTRX decimal.Decimal
	EstimatedTotalTRX       decimal.Decimal
	InsufficientBalance     bool
	ReferenceBlock          int64
	ExpiresAt               time.Time
}

func (s *Service) SupportsMerchantNileTRXPreview() bool {
	return s != nil && s.quotes.tron[TRONNileTRX] != nil
}

// The transfer is sized for the order principal alone. Any bandwidth burn is
// taken directly from the sending wallet. The preview carries no transaction bytes.
func (s *Service) PreviewMerchantNileTRX(ctx context.Context, payer int64, wallet string, usd decimal.Decimal, orderExpiry time.Time) (MerchantNileTRXPreview, error) {
	var empty MerchantNileTRXPreview
	if !s.SupportsMerchantNileTRXPreview() || !usd.IsPositive() || !usd.Equal(usd.Truncate(2)) {
		return empty, badTarget("invalid Nile merchant preview")
	}
	if s.limiter == nil {
		return empty, nileEstimateUnavailable("Nile quote limiter not configured")
	}
	if err := s.limiter.Allow(ctx, payer); err != nil {
		return empty, err
	}
	prices, err := s.depositPrices(ctx, TRONNileTRX, time.Now())
	if err != nil {
		return empty, err
	}
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, prices.pay, 6)
	sun := principal.Shift(6).BigInt()
	if !sun.IsInt64() {
		return empty, badTarget("Nile merchant principal exceeds signed sun range")
	}
	cost, err := s.estimateNileTRXTransfer(ctx, wallet, s.quotes.tron[TRONNileTRX].recipient, sun.Int64())
	if err != nil {
		return empty, err
	}
	if !cost.ActiveRecipient {
		return empty, nileEstimateUnavailable("merchant preview requires an active Nile collection wallet")
	}
	expires := min(orderExpiry.UnixMilli(), prices.until.UnixMilli(), cost.Reference.Timestamp+depositPreviewTTL.Milliseconds())
	if time.Now().UnixMilli() >= expires {
		return empty, nileEstimateUnavailable("Nile merchant preview expired")
	}
	estimated := decimal.New(cost.EstimatedBurnSun, -6)
	total := principal.Add(estimated)
	return MerchantNileTRXPreview{
		USDPerTRX: prices.pay, PrincipalTRX: principal, EstimatedBurnTRX: estimated, EstimatedTotalTRX: total,
		BurnWithoutBandwidthTRX: decimal.New(cost.BurnWithoutBandwidthSun, -6),
		InsufficientBalance:     total.GreaterThan(decimal.New(cost.TreasuryBalanceSun, -6)),
		ReferenceBlock:          cost.Reference.Height, ExpiresAt: time.UnixMilli(expires),
	}, nil
}
