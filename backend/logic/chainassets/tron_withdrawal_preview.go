package chainassets

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/shopspring/decimal"
)

type NileTRXWithdrawalPreview struct {
	ActivationFeeSun                      int64
	FirstReceiptFeeTRX                    decimal.Decimal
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
	net, capSun, estimated, extra, err := c.withdrawalBudget(sender, recipient)
	if err != nil {
		return empty, err
	}
	if c.TreasuryBalanceSun < net+capSun {
		return empty, nileEstimateUnavailable("insufficient Nile treasury balance")
	}
	expires := time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL)
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !time.Now().Before(expires) {
		return empty, nileEstimateUnavailable("Nile withdrawal preview expired")
	}
	return NileTRXWithdrawalPreview{
		ActivationFeeSun:   c.ActivationSun,
		NetTRX:             decimal.New(net, -6),
		FirstReceiptFeeTRX: decimal.New(extra, -6),
		EstimatedFeeTRX:    decimal.New(estimated, -6),
		FeeBudgetTRX:       decimal.New(capSun, -6),
		EstimatedDebitUSD:  decimal.New(net+estimated, -6).Mul(prices.pay).Truncate(2),
		USDPerTRX:          prices.pay,
		RateVersion:        prices.version,
		RateSource:         prices.source,
		ExpiresAt:          expires,
	}, nil
}

// Activating a new wallet uses the account-creation tariff and staked bandwidth.
func (c NileTRXTransferCost) withdrawalBudget(sender, recipient string) (net, capSun, estimated, extra int64, err error) {
	if c.ActiveRecipient {
		var size int64
		net, capSun, size, err = c.fitNileWithdrawal(sender, recipient)
		return net, capSun, nileBandwidthBurn(size, capSun, c.StakedAvailable, c.FreeAvailable), 0, err
	}
	capSun = c.BurnWithoutBandwidthSun
	net = c.AmountSun - capSun
	if net <= 0 {
		return 0, 0, 0, 0, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("TRX activation budget exhausts withdrawal"))
	}
	size, err := c.transferBandwidth(sender, recipient, net)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	extra, estimated, err = c.activationPremium(size)
	return
}

func (c NileTRXTransferCost) transferBandwidth(sender, recipient string, sun int64) (int64, error) {
	tx := tronnative.Transfer{Sender: sender, Recipient: recipient, Sun: sun, Reference: c.Reference, Expiration: c.Reference.Timestamp + tronnative.Lifetime.Milliseconds()}
	raw, err := tx.Raw()
	if err != nil {
		return 0, err
	}
	return int64(tronnative.SingleSignatureBandwidth(raw)), nil
}

func (c NileTRXTransferCost) activationPremium(bytes int64) (int64, int64, error) {
	if bytes <= 0 || c.SunPerBandwidth > math.MaxInt64/bytes || c.creationMultiplier > math.MaxInt64/bytes {
		return 0, 0, nileEstimateUnavailable("invalid activation bandwidth")
	}
	estimated := c.ActivationSun
	if c.StakedAvailable < bytes*c.creationMultiplier {
		estimated = c.BurnWithoutBandwidthSun
	}
	ordinary := nileBandwidthBurn(bytes, bytes*c.SunPerBandwidth, c.StakedAvailable, c.FreeAvailable)
	return max(0, estimated-ordinary), estimated, nil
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
		return 0, 0, 0, apperror.New(apperror.WithdrawalBudgetTooLow, fmt.Errorf("TRX bandwidth budget exceeds withdrawal"))
	}
	return net, budget, bandwidth, nil
}

// CheckNileTRXWithdrawal reads a fresh head for the exact confirmed net amount.
// Price feed outages leave the order ready for retry. A changed price, destination
// activation, or an increased burn above the authorization requires a new quote.
func (s *Service) CheckNileTRXWithdrawal(ctx context.Context, sender, recipient string, net, budget, rate decimal.Decimal, source string, activationFeeSun int64, extraAuthorized bool) (tronnative.Transfer, time.Time, error) {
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
	plan, err := s.CheckNileTRXTransfer(ctx, sender, recipient, net.IntPart(), budget, activationFeeSun, extraAuthorized)
	if err != nil {
		return empty, time.Time{}, err
	}
	if prices.until.Before(plan.ExpiresAt) {
		plan.ExpiresAt = prices.until
	}
	return plan.Transfer, plan.ExpiresAt, nil
}

// NileTransferPlan binds an exact transfer to a fresh reference and the full burn
// without bandwidth. It never changes an accepted merchant exchange rate.
type NileTransferPlan struct {
	Transfer  tronnative.Transfer
	BudgetSun int64
	ExpiresAt time.Time
}

type NileTransferChecker interface {
	CheckNileUSDTTransfer(context.Context, string, string, string, decimal.Decimal, int64, bool) (NileTransferPlan, error)
	CheckNileTRXTransfer(context.Context, string, string, int64, decimal.Decimal, int64, bool) (NileTransferPlan, error)
}

func (s *Service) CheckNileTRXTransfer(ctx context.Context, sender, recipient string, net int64, budget decimal.Decimal, activationFeeSun int64, extraAuthorized bool) (NileTransferPlan, error) {
	c, err := s.NileTRXWithdrawalCost(ctx, sender, recipient, net)
	if errors.Is(err, errNileRecipientType) {
		return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
	}
	if err != nil {
		return NileTransferPlan{}, err
	}
	if !c.ActiveRecipient && c.ActivationSun != activationFeeSun {
		return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
	}
	if !c.ActiveRecipient && !extraAuthorized {
		size, err := c.transferBandwidth(sender, recipient, net)
		if err != nil {
			return NileTransferPlan{}, err
		}
		extra, _, err := c.activationPremium(size)
		if err != nil {
			return NileTransferPlan{}, err
		}
		if extra > 0 {
			return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
		}
	}
	if decimal.NewFromInt(c.BurnWithoutBandwidthSun).GreaterThan(budget) {
		return NileTransferPlan{}, ErrNileWithdrawalTermsChanged
	}
	if c.AmountSun > c.TreasuryBalanceSun || c.BurnWithoutBandwidthSun > c.TreasuryBalanceSun-c.AmountSun {
		return NileTransferPlan{}, nileEstimateUnavailable("insufficient Nile treasury balance")
	}
	return NileTransferPlan{Transfer: tronnative.Transfer{Sender: sender, Recipient: recipient, Sun: c.AmountSun, Reference: c.Reference, Expiration: c.Reference.Timestamp + tronnative.Lifetime.Milliseconds()},
		BudgetSun: c.BurnWithoutBandwidthSun, ExpiresAt: time.UnixMilli(c.Reference.Timestamp).Add(depositPreviewTTL)}, nil
}

var ErrNileWithdrawalTermsChanged = errors.New("Nile withdrawal terms changed")
