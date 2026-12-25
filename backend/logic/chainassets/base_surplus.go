package chainassets

import (
	"context"
	"math/big"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/core/types"
)

type BaseSurplusQuote struct {
	Sponsor, BudgetWei, ETHUSD, USDCUSD string
	ValidUntil                          int64
}

func (s *Service) QuoteBaseSurplus(ctx context.Context, user int64, asset, wallet string, gross *big.Int) (BaseSurplusQuote, error) {
	var q BaseSurplusQuote
	if !IsBaseWithdrawalAsset(asset) || !s.SupportsMerchantBase(asset) || s.limiter == nil {
		return q, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return q, err
	}
	sender := strings.ToLower(s.quotes.base[asset].FeePayer)
	if sender == wallet || gross.Sign() <= 0 || gross.BitLen() > 256 {
		return q, apperror.New(apperror.Conflict, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[asset].network)
	if err != nil {
		return q, err
	}
	until := n.block.expiresAt().Unix()
	if asset == baseusdc.AssetID {
		prices, err := s.depositPrices(ctx, asset, time.Now())
		if err != nil {
			return q, err
		}
		q.ETHUSD, q.USDCUSD = prices.native.String(), prices.pay.String()
		until = min(until, prices.until.Unix())
	}
	sim, err := n.simulateChange(asset, sender, wallet, gross, false)
	if err != nil {
		return q, err
	}
	cap := sim.budget()
	if cap.Sign() <= 0 || cap.BitLen() > 256 || time.Now().Unix() >= until {
		return q, ErrBaseWithdrawalTermsChanged
	}
	required := gross
	if asset == baseusdc.AssetID {
		required = cap
	}
	if err = n.checkWithdrawalWallets(sender, wallet, required); err != nil {
		return q, err
	}
	q.Sponsor, q.BudgetWei, q.ValidUntil = sender, cap.String(), until
	return q, nil
}

// Repeat the code and treasury checks for the exact signed amount. The network
// may have changed since the wallet authorized the quote.
func (s *Service) CheckBaseSurplusBudget(ctx context.Context, tx *types.Transaction, from string, cap *big.Int) error {
	return s.checkBaseChangeBudget(ctx, tx, from, cap, true)
}

// BaseTreasuryBudget uses the exact internal transfer, without deposit quotes,
// exchange rates or customer fees. Review must fit the original ceiling.
func (s *Service) BaseTreasuryBudget(ctx context.Context, asset, from, to string, amount *big.Int, reviewedWei string) (string, error) {
	if !IsBaseWithdrawalAsset(asset) || s.limiter == nil || amount == nil || amount.Sign() <= 0 || amount.BitLen() > 256 {
		return "", apperror.New(apperror.InvalidArgument, nil)
	}
	if err := s.limiter.Allow(ctx, treasurySubject); err != nil {
		return "", err
	}
	if reviewedWei != "" {
		budget, ok := new(big.Int).SetString(reviewedWei, 10)
		if !ok || budget.Sign() <= 0 {
			return "", ErrBaseWithdrawalTermsChanged
		}
		_, _, err := s.BaseSurplusEnvelope(ctx, asset, from, to, amount, budget)
		if err != nil {
			return "", err
		}
		return reviewedWei, nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, Network{ID: BaseSepolia, Family: Base, Testnet: true})
	if err != nil {
		return "", err
	}
	sim, err := n.simulateChange(asset, from, to, amount, false)
	if err != nil {
		return "", err
	}
	cap := sim.budget()
	required := new(big.Int).Set(cap)
	if asset == BaseSepoliaETH {
		required.Add(required, amount)
	}
	if err = n.checkWithdrawalWallets(from, to, required); err != nil {
		return "", err
	}
	if time.Now().After(n.block.expiresAt()) {
		return "", ErrBaseWithdrawalTermsChanged
	}
	return cap.String(), nil
}
