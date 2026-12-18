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
	NetworkCap, FundingCap                            decimal.Decimal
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
	if merchantID <= 0 {
		return empty, apperror.New(apperror.Conflict, nil)
	}
	if err := s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	prices, err := s.depositPrices(ctx, TONDepositTestUSDT, now())
	if err != nil {
		return empty, err
	}
	sim, err := s.simulateTONUSDTRefund(ctx, q, nil, depositPreviewTTL, now)
	if err != nil {
		return empty, err
	}
	expires := min(prices.until.UnixMilli(), sim.head.Add(depositPreviewTTL).UnixMilli())
	if now().UnixMilli() >= expires {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("TON USDT refund estimate expired"))
	}
	cost := sim.cost
	return TONUSDTRefundEstimate{USDPerTON: prices.native, USDPerUSDT: prices.pay, NetworkFee: cost.network, AccountFunding: cost.reserve, FirstReceipt: sim.first, ExpiresAt: expires, NetworkCap: cost.network.Add(sim.allowance), FundingCap: cost.reserve}, nil
}

type tonUSDTRefundSimulation struct {
	plan      TONMerchantReturn
	head      time.Time
	first     bool
	cost      tonMerchantChange
	allowance decimal.Decimal
}

// Only the stored merchant grant is used at execution. Current market rates
// never reprice a refund and unused network budget cannot pay for funding.
func (s *Service) CheckMerchantTONUSDTRefund(ctx context.Context, q DepositPreview, network, funding int64, original *TONMerchantReturn) (TONMerchantReturn, error) {
	if !s.SupportsMerchantTONUSDTPreview() || network <= 0 || funding < 0 {
		return TONMerchantReturn{}, errors.New("invalid TON USDT refund authorization")
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	sim, err := s.simulateTONUSDTRefund(ctx, q, original, 0, time.Now)
	if err != nil {
		return TONMerchantReturn{}, err
	}
	if sim.cost.network.Add(sim.allowance).GreaterThan(decimal.New(network, -9)) || sim.cost.reserve.GreaterThan(decimal.New(funding, -9)) {
		return TONMerchantReturn{}, errors.New("Jetton refund exceeds network or funding authorization")
	}
	return sim.plan, nil
}

func (s *Service) simulateTONUSDTRefund(ctx context.Context, q DepositPreview, original *TONMerchantReturn, quoteWindow time.Duration, now func() time.Time) (tonUSDTRefundSimulation, error) {
	var empty tonUSDTRefundSimulation
	route := s.quotes.ton[TONDepositTestUSDT]
	if q.FeePayer != route.platform || q.Recipient != route.platform {
		return empty, apperror.New(apperror.Conflict, errors.New("original TON USDT merchant route required"))
	}
	principal, err := q.MerchantTONUSDTPrincipal()
	if err != nil || !principal.Shift(tonJettonDecimals).BigInt().IsInt64() {
		return empty, apperror.New(apperror.Conflict, errors.New("invalid USDT refund principal"))
	}
	payer, err := tonQuotedWallet(q.WalletAddress, q.TON.UserKey, q.TON.UserSeqno)
	if err != nil || payer.addr.StringRaw() == route.platform {
		return empty, apperror.New(apperror.Conflict, errors.New("original payer W5 required"))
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
	plan := TONMerchantReturn{FullUSDTRefund: true, Seqno: uint32(platform.seqno), ValidUntil: uint32(head.Add(tonRelayValidity).Unix()), SentNano: TONJettonTransferNano, JettonAtoms: principal.Shift(tonJettonDecimals).IntPart()}
	if original != nil {
		if original.ValidUntil > plan.ValidUntil || int64(original.ValidUntil) <= now().Unix() {
			return empty, errors.New("original Jetton refund deadline unavailable")
		}
		plan.ValidUntil = original.ValidUntil
		if plan != *original {
			return empty, errors.New("original Jetton refund sequence or amount changed")
		}
	}
	query, err := plan.JettonQuery(q)
	if err != nil {
		return empty, err
	}
	cost, err := s.emulateMerchantJettonReturn(ctx, n, ep, platform, payer, owner.Status, *token, plan, query, principal.Shift(tonJettonDecimals).BigInt(), head)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	// Active receiver storage can accrue until inclusion. The quote also
	// covers the wait for approval within its validity window.
	var allowance decimal.Decimal
	if token.receiverActive {
		schedule, err := s.tonStoragePrices(ctx, n, ep)
		if err != nil {
			return empty, err
		}
		end := int64(plan.ValidUntil)
		end += int64(quoteWindow.Seconds())
		allowance, err = tonRelayStorageCost(schedule, head.Unix(), end, token.receiverStorage)
		if err != nil {
			return empty, err
		}
	}
	return tonUSDTRefundSimulation{plan: plan, cost: cost, head: head, first: !token.receiverActive, allowance: allowance}, nil
}
