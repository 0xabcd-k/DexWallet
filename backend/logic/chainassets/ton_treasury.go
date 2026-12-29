package chainassets

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
)

// TONMovePlan keeps the exact amount, source wallet sequence and estimates
// together through signing. Both amounts are specified in atomic units.
type TONMovePlan struct {
	Native TONWithdrawalPreview
	Jetton TONUSDTWithdrawalPreview
}

type TONMoveEstimator interface {
	EstimateTONMove(context.Context, TONWithdrawalConfig, string, string, int64) (TONMovePlan, error)
}

func (s *Service) EstimateTONMove(ctx context.Context, c TONWithdrawalConfig, asset, recipient string, atoms int64) (TONMovePlan, error) {
	var plan TONMovePlan
	if s.limiter == nil {
		return plan, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, treasurySubject); err != nil {
		return plan, err
	}
	var err error
	switch asset {
	case TONTestnetNative:
		plan.Native, err = s.CheckTONSettlement(ctx, c, recipient, "", atoms)
	case TONDepositTestUSDT:
		plan.Jetton, err = s.CheckTONUSDTSettlement(ctx, c, recipient, "", atoms)
	default:
		err = badTarget("unsupported TON treasury transfer")
	}
	return plan, err
}
