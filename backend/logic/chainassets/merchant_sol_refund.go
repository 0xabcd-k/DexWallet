package chainassets

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/mr-tron/base58"
)

// SignedMerchantSOLSource verifies both signatures locally, including when
// confirming or reviewing a quote after the network check has completed.
func (q DepositPreview) SignedMerchantSOLSource(userSignature, signature string) (MerchantSolPayment, []byte, error) {
	if q.AssetID != SolanaDevnetSOL || q.CombinedBalanceUSD != "" {
		return MerchantSolPayment{}, nil, errors.New("expected a native SOL merchant payment")
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return MerchantSolPayment{}, nil, err
	}
	wire, _, err := payment.signedWire(q, userSignature, signature)
	return payment, wire, err
}

// QuoteMerchantSOLRefund derives the transfer from a fully signed, settled
// native SOL payment. The caller cannot choose a destination or a coin amount.
func (s *Service) QuoteMerchantSOLRefund(ctx context.Context, merchantID int64, q DepositPreview, userSignature, signature string, slot int64) (MerchantSolPayment, SolReturnQuote, error) {
	var empty MerchantSolPayment
	var none SolReturnQuote
	if !s.SupportsMerchantSol(SolanaDevnetSOL) || s.limiter == nil || merchantID <= 0 {
		return empty, none, apperror.New(apperror.ServiceUnavailable, nil)
	}
	route := s.quotes.solana[SolanaDevnetSOL]
	if q.Recipient != base58.Encode(route.recipient[:]) || q.FeePayer != base58.Encode(route.payer[:]) {
		return empty, none, apperror.New(apperror.Conflict, errors.New("native SOL refund route differs from original payment"))
	}
	payment, wire, err := q.SignedMerchantSOLSource(userSignature, signature)
	if err != nil {
		return empty, none, apperror.New(apperror.Conflict, err)
	}
	// Merchant keys use the negative half of the rate-limit namespace. They
	// never consume the original payer's personal query budget.
	if err = s.limiter.Allow(ctx, -merchantID); err != nil {
		return empty, none, err
	}
	observation, err := s.ObserveSolDeposit(ctx, wire, payment.Terms)
	if err != nil {
		return empty, none, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("verify original SOL payment: %w", err))
	}
	if !observation.Finalized || observation.Failed || observation.Slot != slot || observation.Fee != payment.Terms.FeeLamports {
		return empty, none, apperror.New(apperror.Conflict, errors.New("original SOL payment not confirmed at recorded slot"))
	}
	atoms := payment.Principal.Shift(9).String()
	quote, err := s.priceSolReturn(ctx, q.AssetID, q.FeePayer, q.WalletAddress, atoms)
	if err != nil {
		return empty, none, err
	}
	if !time.Now().Before(quote.Expires) {
		return empty, none, apperror.New(apperror.ServiceUnavailable, errors.New("SOL refund price expired during quote"))
	}
	return payment, quote, nil
}

// Requote only network costs. The original USD rate remains binding even when
// the market feed has moved since the merchant approved the refund.
func (s *Service) MerchantSOLRetryFee(ctx context.Context, merchantID int64, sender, recipient, atoms string) (int64, time.Time, error) {
	if !s.SupportsMerchantSol(SolanaDevnetSOL) || s.limiter == nil || merchantID <= 0 {
		return 0, time.Time{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if sender != base58.Encode(s.quotes.solana[SolanaDevnetSOL].payer[:]) {
		return 0, time.Time{}, apperror.New(apperror.Conflict, errors.New("refund sponsor changed"))
	}
	if err := s.limiter.Allow(ctx, -merchantID); err != nil {
		return 0, time.Time{}, err
	}
	expiry := time.Now().Add(depositPreviewTTL).UTC().Truncate(time.Millisecond)
	transfer, err := s.SolReturnTransfer(ctx, SolanaDevnetSOL, sender, recipient, atoms)
	if err != nil {
		return 0, time.Time{}, apperror.New(apperror.ServiceUnavailable, err)
	}
	if !time.Now().Before(expiry) {
		return 0, time.Time{}, apperror.New(apperror.ServiceUnavailable, errors.New("refund gas quote expired"))
	}
	return transfer.Fee, expiry, nil
}
