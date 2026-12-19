package chainassets

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
)

// SupportsCombinedSolRefundAsset limits settled split refunds independently
// of the assets supported for new merchant payments.
func SupportsCombinedSolRefundAsset(asset string) bool {
	return asset == SolanaDevnetSOL || asset == SolanaDevnetUSDC
}

func (q DepositPreview) SignedMerchantRefundSource(asset, userSignature, signature string) (MerchantSolPayment, []byte, error) {
	if !merchantSolAsset(asset) || q.AssetID != asset || (q.CombinedBalanceUSD != "" && !SupportsCombinedSolRefundAsset(asset)) {
		return MerchantSolPayment{}, nil, errors.New("unsupported Solana merchant payment on the refund route")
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
	return s.quoteMerchantSolanaRefund(ctx, merchantID, SolanaDevnetSOL, q, userSignature, signature, slot, 0)
}

// The original collector may have received an ATA reserve from the platform.
// Reconcile it against the receipt but never add it to the USDC to return.
func (s *Service) QuoteMerchantUSDCRefund(ctx context.Context, merchantID int64, q DepositPreview, userSignature, signature string, slot, funding int64) (MerchantSolPayment, SolReturnQuote, error) {
	return s.quoteMerchantSolanaRefund(ctx, merchantID, SolanaDevnetUSDC, q, userSignature, signature, slot, funding)
}

// Test USDT is identified by the current Devnet mint and the signed original
// payment. A similarly named token on another mint cannot supply a price.
func (s *Service) QuoteMerchantTestUSDTRefund(ctx context.Context, merchantID int64, q DepositPreview, userSignature, signature string, slot, funding int64) (MerchantSolPayment, SolReturnQuote, error) {
	return s.quoteMerchantSolanaRefund(ctx, merchantID, s.MerchantTestUSDTAssetID(), q, userSignature, signature, slot, funding)
}

func (s *Service) quoteMerchantSolanaRefund(ctx context.Context, merchantID int64, asset string, q DepositPreview, userSignature, signature string, slot, funding int64) (MerchantSolPayment, SolReturnQuote, error) {
	var empty MerchantSolPayment
	var none SolReturnQuote
	if !s.SupportsMerchantSol(asset) || s.limiter == nil || merchantID <= 0 {
		return empty, none, apperror.New(apperror.ServiceUnavailable, nil)
	}
	route := s.quotes.solana[asset]
	if q.Recipient != base58.Encode(route.recipient[:]) || q.FeePayer != base58.Encode(route.payer[:]) {
		return empty, none, apperror.New(apperror.Conflict, errors.New("Solana refund route differs from original payment"))
	}
	payment, wire, err := q.SignedMerchantRefundSource(asset, userSignature, signature)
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
		return empty, none, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("verify original Solana payment: %w", err))
	}
	if !observation.Finalized || observation.Failed || observation.Slot != slot || observation.Fee != payment.Terms.FeeLamports || observation.Funding != funding {
		return empty, none, apperror.New(apperror.Conflict, errors.New("original Solana payment differs from recorded settlement"))
	}
	decimals := int32(9)
	if _, token := SolanaTokenMint(asset); token {
		decimals = solanaspl.Decimals
	}
	atoms := payment.Principal.Shift(decimals).String()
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
func (s *Service) MerchantSolanaRetry(ctx context.Context, merchantID int64, asset, sender, recipient, atoms string) (SolReturnTransfer, time.Time, error) {
	if !s.SupportsMerchantSol(asset) || s.limiter == nil || merchantID <= 0 {
		return SolReturnTransfer{}, time.Time{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if sender != base58.Encode(s.quotes.solana[asset].payer[:]) {
		return SolReturnTransfer{}, time.Time{}, apperror.New(apperror.Conflict, errors.New("refund sponsor changed"))
	}
	if err := s.limiter.Allow(ctx, -merchantID); err != nil {
		return SolReturnTransfer{}, time.Time{}, err
	}
	expiry := time.Now().Add(depositPreviewTTL).UTC().Truncate(time.Millisecond)
	transfer, err := s.SolReturnTransfer(ctx, asset, sender, recipient, atoms)
	if err != nil {
		return SolReturnTransfer{}, time.Time{}, apperror.New(apperror.ServiceUnavailable, err)
	}
	if !time.Now().Before(expiry) {
		return SolReturnTransfer{}, time.Time{}, apperror.New(apperror.ServiceUnavailable, errors.New("refund gas quote expired"))
	}
	return transfer, expiry, nil
}
