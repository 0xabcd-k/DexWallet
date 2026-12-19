package chainassets

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

type BaseRefundEstimate struct {
	AssetRate, ETHRate decimal.Decimal
	Fee                BaseChangeGasQuote
	BlockHash          string
	Expires            time.Time
}

// Simulate only the original principal. The payment's unused budget has its own return.
func (s *Service) EstimateMerchantBaseRefund(ctx context.Context, merchantID int64, q DepositPreview) (BaseRefundEstimate, error) {
	var empty BaseRefundEstimate
	if !IsBaseWithdrawalAsset(q.AssetID) || !s.SupportsMerchantBase(q.AssetID) || s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if merchantID <= 0 || !strings.EqualFold(q.FeePayer, s.quotes.base[q.AssetID].FeePayer) {
		return empty, apperror.New(apperror.Conflict, errors.New("original Base merchant route required"))
	}
	terms, err := q.MerchantBasePayment()
	if err != nil || (q.CombinedBalanceUSD != "" && q.AssetID != BaseSepoliaETH) {
		return empty, apperror.New(apperror.Conflict, err)
	}
	if err := s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, q.AssetID, time.Now())
	if err != nil {
		return empty, err
	}
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[q.AssetID].network)
	if err != nil {
		return empty, err
	}
	sim, err := n.simulateChange(q.AssetID, q.FeePayer, q.WalletAddress, terms.Principal.Shift(terms.Decimals).BigInt(), false)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	cost, err := n.baseReturnCost(sim, prices.native)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	expires := n.block.expiresAt()
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !expires.After(time.Now()) {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("Base refund estimate expired"))
	}
	return BaseRefundEstimate{AssetRate: prices.pay, ETHRate: prices.native, Fee: *cost, BlockHash: n.block.Hash.Hex(), Expires: expires}, nil
}
