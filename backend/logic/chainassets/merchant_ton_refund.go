package chainassets

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

// MerchantTONPrincipal reconstructs the merchandise amount at the signed order
// rate. TargetUSD excludes the balance contribution. The original payment
// accounts for both the consumed Gas and the unused change.
func (q DepositPreview) MerchantTONPrincipal() (decimal.Decimal, error) {
	if q.AssetID != TONTestnetNative || q.TON == nil || q.MerchantOrderIdx == "" || q.Beneficiary != nil ||
		q.PayDecimals != 9 || q.GasUSDPerCoin != q.USDPerCoin || !rateSyntax.MatchString(q.USDPerCoin) || !rateSyntax.MatchString(q.TargetUSD) ||
		!rateSyntax.MatchString(q.PayQuantity) || !rateSyntax.MatchString(q.MaxGas) || q.MaxGas != q.EstimatedGas {
		return decimal.Zero, errors.New("expected native TON merchant payment")
	}
	rate, usd := decimal.RequireFromString(q.USDPerCoin), decimal.RequireFromString(q.TargetUSD)
	budget := decimal.RequireFromString(q.MaxGas)
	if !rate.IsPositive() || !usd.IsPositive() || !budget.IsPositive() || !budget.Shift(9).IsInteger() {
		return decimal.Zero, errors.New("invalid TON payment amounts")
	}
	principal, _ := merchantCoinAmounts(usd, decimal.Zero, rate, 9)
	if !principal.Add(budget).Equal(decimal.RequireFromString(q.PayQuantity)) {
		return decimal.Zero, errors.New("TON principal and fee budget differ from signed amount")
	}
	return principal, nil
}

type TONRefundEstimate struct {
	Rate, Sent, Gain, RecipientFee, NetworkFee, Cap decimal.Decimal
	ExpiresAt                                       int64
}

func (s *Service) EstimateMerchantTONRefund(ctx context.Context, merchantID int64, q DepositPreview) (TONRefundEstimate, error) {
	return s.estimateMerchantTONRefund(ctx, merchantID, q, time.Now)
}

func (s *Service) estimateMerchantTONRefund(ctx context.Context, merchantID int64, q DepositPreview, now func() time.Time) (TONRefundEstimate, error) {
	var empty TONRefundEstimate
	if !s.SupportsMerchantTONPreview() || s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	route := s.quotes.ton[TONTestnetNative]
	if merchantID <= 0 || q.FeePayer != route.platform || q.Recipient != route.platform {
		return empty, apperror.New(apperror.Conflict, errors.New("original TON merchant route required"))
	}
	principal, err := q.MerchantTONPrincipal()
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	original, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil || original.addr.StringRaw() == route.platform {
		return empty, apperror.New(apperror.Conflict, err)
	}
	if err = s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, TONTestnetNative, now())
	if err != nil {
		return empty, err
	}
	n, ep := s.quotes.assets[TONTestnetNative].network, route.emulator
	at, err := s.tonDepositHead(ctx, n, ep, now)
	if err != nil {
		return empty, err
	}
	src, err := s.tonDepositWallet(ctx, n, ep, route.platform)
	if err != nil {
		return empty, err
	}
	if src.seqno >= math.MaxUint32 {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("W5 sequence exhausted"))
	}
	dst, err := s.tonDepositWallet(ctx, n, ep, original.addr.StringRaw())
	if err != nil {
		return empty, err
	}
	storage, err := s.tonStoragePrices(ctx, n, ep)
	if err != nil {
		return empty, err
	}
	// The quote and the later W5 signature have distinct deadlines. Cover
	// storage drift while the quote is open, without adding it to the transfer.
	pending, err := tonRelayStorageCost(storage, at.Unix(), at.Add(depositPreviewTTL).Unix(), dst.storage)
	if err != nil {
		return empty, err
	}
	rent, err := tonStorageRent(storage, dst, at, nil)
	if err != nil {
		return empty, err
	}
	// Reserve for the recipient's possible storage growth through inclusion.
	// The simulation already excludes historical storage of the platform W5.
	gain := principal.Add(rent.w5)
	quote, err := s.estimateTONMerchantChange(ctx, n, ep, src, dst, gain, at, rent.w5)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	expires := min(prices.until.UnixMilli(), at.Add(depositPreviewTTL).UnixMilli())
	if now().UnixMilli() >= expires {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("TON refund estimate expired"))
	}
	return TONRefundEstimate{Rate: prices.native, Sent: quote.sent, Gain: gain, RecipientFee: quote.sent.Sub(gain), NetworkFee: quote.budget.Sub(rent.w5), Cap: quote.budget.Add(pending), ExpiresAt: expires}, nil
}
