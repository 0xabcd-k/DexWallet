package chainassets

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

// Only the signed merchandise amount is refundable. Do not include the fee
// portion of the original Jetton transfer, even when change has not arrived.
func (q DepositPreview) MerchantTONUSDTPrincipal() (decimal.Decimal, error) {
	if q.AssetID != TONDepositTestUSDT || q.MerchantOrderIdx == "" || q.Beneficiary != nil || q.CombinedBalanceUSD != "" ||
		q.PayDecimals != tonJettonDecimals || q.MaxGas != q.EstimatedGas || !rateSyntax.MatchString(q.TargetUSD) ||
		!rateSyntax.MatchString(q.USDPerCoin) || !rateSyntax.MatchString(q.PayQuantity) {
		return decimal.Zero, errors.New("expected single TON merchant USDT payment")
	}
	principal, fee, err := q.merchantJettonAmounts()
	if err != nil {
		return decimal.Zero, err
	}
	if !principal.IsPositive() || !principal.Add(fee).Equal(decimal.RequireFromString(q.PayQuantity)) {
		return decimal.Zero, errors.New("USDT principal and fee differ from original transfer")
	}
	return principal, nil
}

type TONUSDTRefundEstimate struct {
	USDPerTON, USDPerUSDT, NetworkFee, AccountFunding decimal.Decimal
	FirstReceipt                                      bool
	ExpiresAt                                         int64
}

func (s *Service) EstimateMerchantTONUSDTRefund(ctx context.Context, merchantID int64, q DepositPreview) (TONUSDTRefundEstimate, error) {
	return s.estimateMerchantTONUSDTRefund(ctx, merchantID, q, time.Now)
}

func (s *Service) estimateMerchantTONUSDTRefund(ctx context.Context, merchantID int64, q DepositPreview, now func() time.Time) (TONUSDTRefundEstimate, error) {
	var empty TONUSDTRefundEstimate
	if !s.SupportsMerchantTONUSDTPreview() || s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	route := s.quotes.ton[TONDepositTestUSDT]
	if merchantID <= 0 || q.FeePayer != route.platform || q.Recipient != route.platform {
		return empty, apperror.New(apperror.Conflict, errors.New("original TON USDT merchant route required"))
	}
	principal, err := q.MerchantTONUSDTPrincipal()
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	payer, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil || payer.addr.StringRaw() == route.platform {
		return empty, apperror.New(apperror.Conflict, errors.New("original payer W5 required"))
	}
	changeQuery, err := q.MerchantReturnQuery()
	if err != nil {
		return empty, apperror.New(apperror.Conflict, err)
	}
	// Keep the original payment's two return transfers distinguishable even
	// when a refund and a change happen to carry the same number of tokens.
	const refundQueryBit uint64 = 1 << 63
	query := changeQuery ^ refundQueryBit
	if err = s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, TONDepositTestUSDT, now())
	if err != nil {
		return empty, err
	}
	n, ep := s.quotes.assets[TONDepositTestUSDT].network, route.emulator
	head, err := s.tonDepositHead(ctx, n, ep, now)
	if err != nil {
		return empty, err
	}
	platform, err := s.tonDepositWallet(ctx, n, ep, route.platform)
	if err != nil {
		return empty, err
	}
	if platform.seqno >= math.MaxUint32 {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("W5 sequence exhausted"))
	}
	owner, err := s.tonQuoteAccount(ctx, n, ep, payer.addr.StringRaw())
	if err != nil {
		return empty, err
	}
	if _, _, err = owner.withdrawalWallet(payer.key, false); err != nil {
		return empty, err
	}
	token, err := s.tonDepositJetton(ctx, n, ep, platform.addr, payer.addr)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	if token.balance.LessThan(principal) {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("insufficient platform test USDT for refund"))
	}
	plan := TONMerchantReturn{Seqno: uint32(platform.seqno), ValidUntil: uint32(head.Add(tonRelayValidity).Unix())}
	cost, err := s.emulateMerchantJettonReturn(ctx, n, ep, platform, payer, owner.Status, *token, plan, query, principal.Shift(tonJettonDecimals).BigInt(), head)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	expires := min(prices.until.UnixMilli(), head.Add(depositPreviewTTL).UnixMilli())
	if now().UnixMilli() >= expires {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("TON USDT refund estimate expired"))
	}
	return TONUSDTRefundEstimate{USDPerTON: prices.native, USDPerUSDT: prices.pay, NetworkFee: cost.network, AccountFunding: cost.reserve, FirstReceipt: !token.receiverActive, ExpiresAt: expires}, nil
}
