package chainassets

import (
	"context"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/ethereum/go-ethereum/core/types"
)

// The excess and its fee are both in wei. No USD price is needed.
func (s *Service) QuoteBaseSurplus(ctx context.Context, user int64, wallet string, gross *big.Int) (string, string, int64, error) {
	if !s.SupportsMerchantBase(BaseSepoliaETH) || s.limiter == nil {
		return "", "", 0, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return "", "", 0, err
	}
	sender := strings.ToLower(s.quotes.base[BaseSepoliaETH].FeePayer)
	if sender == wallet || gross.Sign() <= 0 || gross.BitLen() > 256 {
		return "", "", 0, apperror.New(apperror.Conflict, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[BaseSepoliaETH].network)
	if err != nil {
		return "", "", 0, err
	}
	if err = n.checkWithdrawalWallets(sender, wallet, gross); err != nil {
		return "", "", 0, err
	}
	sim, err := n.simulateChange(BaseSepoliaETH, sender, wallet, gross, false)
	if err != nil {
		return "", "", 0, err
	}
	cap := sim.budget()
	if cap.Sign() <= 0 || cap.BitLen() > 256 || !time.Now().Before(n.block.expiresAt()) {
		return "", "", 0, ErrBaseWithdrawalTermsChanged
	}
	return sender, cap.String(), n.block.expiresAt().Unix(), nil
}

// Repeat the code and treasury checks for the exact signed amount. The network
// may have changed since the wallet authorized the quote.
func (s *Service) CheckBaseSurplusBudget(ctx context.Context, tx *types.Transaction, from string, cap *big.Int) error {
	return s.checkBaseChangeBudget(ctx, tx, from, cap, true)
}
