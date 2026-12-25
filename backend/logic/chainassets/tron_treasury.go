package chainassets

import (
	"context"
	"strconv"
)

// The source must cover a full burn even if its resources currently cover
// the transfer. Only a solid receipt determines the recorded expense.
type NileTreasuryCost struct {
	BudgetSun, EstimatedSun, EnergyLimitSun, ActivationSun, ExtraSun int64
}

func (s *Service) NileTreasuryFees(ctx context.Context, asset, sender, recipient, atoms string, limit int64) (NileTreasuryCost, error) {
	var q NileTreasuryCost
	if s.limiter == nil {
		return q, nileEstimateUnavailable("treasury quote limiter not configured")
	}
	if err := s.limiter.Allow(ctx, treasurySubject); err != nil {
		return q, err
	}
	switch asset {
	case TRONNileTRX:
		sun, err := strconv.ParseInt(atoms, 10, 64)
		if err != nil || sun <= 0 {
			return q, nileEstimateUnavailable("invalid transfer amount")
		}
		c, err := s.NileTRXWithdrawalCost(ctx, sender, recipient, sun)
		if err != nil {
			return q, err
		}
		if c.AmountSun > c.TreasuryBalanceSun || c.BurnWithoutBandwidthSun > c.TreasuryBalanceSun-c.AmountSun {
			return q, nileEstimateUnavailable("insufficient Nile treasury balance")
		}
		q.BudgetSun, q.EstimatedSun, q.ActivationSun = c.BurnWithoutBandwidthSun, c.EstimatedBurnSun, c.ActivationSun
		if !c.ActiveRecipient {
			size, err := c.transferBandwidth(sender, recipient, sun)
			if err != nil {
				return q, err
			}
			q.ExtraSun, _, err = c.activationPremium(size)
			if err != nil {
				return q, err
			}
		}
	case NileWithdrawalUSDT:
		c, err := s.NileUSDTWithdrawalCost(ctx, sender, recipient, atoms, limit)
		if err != nil {
			return q, err
		}
		if c.TreasuryBalanceSun < c.BurnBudgetSun {
			return q, nileEstimateUnavailable("insufficient treasury TRX")
		}
		q.BudgetSun, q.EstimatedSun, q.EnergyLimitSun, q.ExtraSun = c.BurnBudgetSun, c.ExpectedBurnSun, c.EnergyFeeLimitSun, c.FirstReceiptBurnSun
	default:
		return q, nileEstimateUnavailable("unsupported Nile transfer asset")
	}
	return q, nil
}
