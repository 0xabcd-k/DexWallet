package chainassets

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/shopspring/decimal"
)

type NileTRXWithdrawalPreview struct {
	NetTRX, EstimatedFeeTRX, FeeBudgetTRX decimal.Decimal
	EstimatedDebitUSD, USDPerTRX          decimal.Decimal
	RateVersion, RateSource               string
	ExpiresAt                             time.Time
}

func (s *Service) PreviewNileTRXWithdrawal(ctx context.Context, user int64, sender, recipient string, totalUSD decimal.Decimal) (NileTRXWithdrawalPreview, error) {
	var empty NileTRXWithdrawalPreview
	if !totalUSD.IsPositive() || !totalUSD.Equal(totalUSD.Truncate(2)) {
		return empty, badTarget("expected positive USD to cents")
	}
	if s.limiter == nil {
		return empty, nileEstimateUnavailable("withdrawal quote limiter not configured")
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, TRONNileTRX, time.Now())
	if err != nil {
		return empty, err
	}
	gross, _ := totalUSD.Shift(6).QuoRem(prices.pay, 0)
	if !gross.IsPositive() || !gross.BigInt().IsInt64() {
		return empty, badTarget("unsupported TRX withdrawal amount")
	}
	c, err := s.NileTRXWithdrawalCost(ctx, sender, recipient, gross.IntPart())
	if err != nil {
		return empty, err
	}
	if !c.ActiveRecipient {
		return empty, apperror.New(apperror.WithdrawalNileAccountRequired, nil)
	}
	net, capSun, required, err := c.fitNileWithdrawal(sender, recipient)
	if err != nil {
		return empty, err
	}
	if c.TreasuryBalanceSun < net+capSun {
		return empty, nileEstimateUnavailable("insufficient Nile treasury balance")
	}
	estimated := nileBandwidthBurn(required, capSun, c.StakedAvailable, c.FreeAvailable)
	expires := time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL)
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !time.Now().Before(expires) {
		return empty, nileEstimateUnavailable("Nile withdrawal preview expired")
	}
	return NileTRXWithdrawalPreview{
		NetTRX:            decimal.New(net, -6),
		EstimatedFeeTRX:   decimal.New(estimated, -6),
		FeeBudgetTRX:      decimal.New(capSun, -6),
		EstimatedDebitUSD: decimal.New(net+estimated, -6).Mul(prices.pay).Truncate(2),
		USDPerTRX:         prices.pay,
		RateVersion:       prices.version,
		RateSource:        prices.source,
		ExpiresAt:         expires,
	}, nil
}

// Find the largest amount whose serialized transfer and full burn fit the USD budget.
// At a protobuf amount boundary the fee can jump by more than one sun.
func (c NileTRXTransferCost) fitNileWithdrawal(sender, recipient string) (net, budget, bandwidth int64, err error) {
	tx := tronnative.Transfer{Sender: sender, Recipient: recipient, Reference: c.Reference, Expiration: c.Reference.Timestamp + tronnative.Lifetime.Milliseconds()}
	high := c.AmountSun
	for net < high {
		delta := high - net
		candidate := net + delta/2 + delta%2
		tx.Sun = candidate
		raw, err := tx.Raw()
		if err != nil {
			return 0, 0, 0, err
		}
		size := int64(tronnative.SingleSignatureBandwidth(raw))
		// The largest transfer (AmountSun) was already checked for overflow.
		cost := size * c.SunPerBandwidth
		if cost <= c.AmountSun-candidate {
			net, budget, bandwidth = candidate, cost, size
		} else {
			high = candidate - 1
		}
	}
	if net == 0 {
		return 0, 0, 0, apperror.New(apperror.Unprocessable, fmt.Errorf("TRX bandwidth budget exceeds withdrawal"))
	}
	return net, budget, bandwidth, nil
}

// CheckNileTRXWithdrawal reads a fresh head for the exact confirmed net amount.
// Price feed outages leave the order ready for retry. A changed price, destination
// activation, or an increased burn above the authorization requires a new quote.
func (s *Service) CheckNileTRXWithdrawal(ctx context.Context, sender, recipient string, net, budget, rate decimal.Decimal, source string) (tronnative.Transfer, time.Time, error) {
	var empty tronnative.Transfer
	if !net.IsInteger() || !net.IsPositive() || !net.BigInt().IsInt64() {
		return empty, time.Time{}, badTarget("invalid Nile order amount")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, TRONNileTRX, time.Now())
	if err != nil {
		return empty, time.Time{}, err
	}
	if !prices.pay.Equal(rate) || prices.source != source {
		return empty, time.Time{}, ErrNileWithdrawalTermsChanged
	}
	c, err := s.NileTRXWithdrawalCost(ctx, sender, recipient, net.IntPart())
	if errors.Is(err, errNileRecipientType) {
		return empty, time.Time{}, ErrNileWithdrawalTermsChanged
	}
	if err != nil {
		return empty, time.Time{}, err
	}
	if !c.ActiveRecipient || decimal.NewFromInt(c.BurnWithoutBandwidthSun).GreaterThan(budget) {
		return empty, time.Time{}, ErrNileWithdrawalTermsChanged
	}
	if c.AmountSun > c.TreasuryBalanceSun || c.BurnWithoutBandwidthSun > c.TreasuryBalanceSun-c.AmountSun {
		return empty, time.Time{}, nileEstimateUnavailable("insufficient Nile treasury balance")
	}
	until := time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL)
	if prices.until.Before(until) {
		until = prices.until
	}
	return tronnative.Transfer{Sender: sender, Recipient: recipient, Sun: c.AmountSun, Reference: c.Reference, Expiration: c.Reference.Timestamp + tronnative.Lifetime.Milliseconds()}, until, nil
}

var ErrNileWithdrawalTermsChanged = errors.New("Nile withdrawal terms changed")
