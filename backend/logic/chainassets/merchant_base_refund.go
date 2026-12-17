package chainassets

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

type BaseETHRefundEstimate struct {
	Rate      decimal.Decimal
	Fee       BaseChangeGasQuote
	BlockHash string
	Expires   time.Time
}

// Simulate only the original principal. The payment's unused budget has its own return.
func (s *Service) EstimateMerchantBaseETHRefund(ctx context.Context, merchantID int64, q DepositPreview, principal decimal.Decimal) (BaseETHRefundEstimate, error) {
	var empty BaseETHRefundEstimate
	if !s.SupportsMerchantBase(BaseSepoliaETH) || s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if merchantID <= 0 || q.AssetID != BaseSepoliaETH || !strings.EqualFold(q.FeePayer, s.quotes.base[BaseSepoliaETH].FeePayer) {
		return empty, apperror.New(apperror.Conflict, errors.New("original Base ETH merchant route required"))
	}
	if err := s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, BaseSepoliaETH, time.Now())
	if err != nil {
		return empty, err
	}
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[BaseSepoliaETH].network)
	if err != nil {
		return empty, err
	}
	sim, err := n.simulateChange(q.AssetID, q.FeePayer, q.WalletAddress, principal.Shift(18).BigInt(), false)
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
	return BaseETHRefundEstimate{Rate: prices.native, Fee: *cost, BlockHash: n.block.Hash.Hex(), Expires: expires}, nil
}
