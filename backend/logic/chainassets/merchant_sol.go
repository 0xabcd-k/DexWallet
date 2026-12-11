package chainassets

import (
	"context"
	"errors"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

func merchantSolAsset(id string) bool {
	_, token := SolanaTokenMint(id)
	return id == SolanaDevnetSOL || token
}

func (s *Service) SupportsMerchantSol(asset string) bool {
	return s != nil && merchantSolAsset(asset) && s.quotes.solana[asset] != nil && s.quotes.solReviewAfter[asset] > 0
}

// MerchantTestUSDTAssetID identifies the configured Devnet test mint offered at checkout.
func (s *Service) MerchantTestUSDTAssetID() string {
	if s == nil {
		return ""
	}
	id := SolanaDevnetTestUSDTPrefix + s.endpoints[SolanaDevnet].TestUSDTContract
	if !s.SupportsMerchantSol(id) {
		return ""
	}
	return id
}

func (s *Service) PreviewMerchantSol(ctx context.Context, payer int64, asset, order, usd, wallet string) (DepositPreview, error) {
	q, _, err := s.priceMerchantSol(ctx, payer, asset, order, usd, wallet)
	return q, err
}

func (s *Service) priceMerchantSol(ctx context.Context, payer int64, asset, order, usd, wallet string) (DepositPreview, MerchantSolPayment, error) {
	if order == "" || !s.SupportsMerchantSol(asset) {
		return DepositPreview{}, MerchantSolPayment{}, badTarget("merchant Solana route unavailable")
	}
	q, err := s.previewSolanaDeposit(ctx, payer, asset, depositAmount{usd: usd, merchantOrder: order}, wallet)
	if err != nil {
		return q, MerchantSolPayment{}, err
	}
	q.QuoteIdx, q.MaxGas = q.SolOrderIdx, q.EstimatedGas
	payment, err := q.MerchantSolPayment()
	return q, payment, err
}

// The execution snapshot stays on the server. The checkout API returns display fields separately.
type CombinedSolEstimate struct {
	Snapshot                                                      DepositPreview
	USDPerSOL, PrincipalSOL, EstimatedFeeSOL, MaxFeeSOL, TotalSOL string
	FailureCapUSD                                                 decimal.Decimal
	InsufficientSOL                                               bool
	ExpiresAt                                                     int64
}

func (s *Service) EstimateCombinedSol(ctx context.Context, payer int64, order, chainUSD, wallet string) (CombinedSolEstimate, error) {
	var empty CombinedSolEstimate
	q, payment, err := s.priceMerchantSol(ctx, payer, SolanaDevnetSOL, order, chainUSD, wallet)
	if err != nil {
		return empty, err
	}
	cap, err := q.SolFailureBudget()
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	entry := s.quotes.assets[SolanaDevnetSOL]
	raw, err := s.solana(ctx, entry.network, s.endpoints[SolanaDevnet], wallet, entry.asset)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	balance, err := decimal.NewFromString(raw)
	if err != nil {
		return empty, err
	}
	return CombinedSolEstimate{
		Snapshot: q, USDPerSOL: q.USDPerCoin, PrincipalSOL: payment.Principal.String(), EstimatedFeeSOL: q.EstimatedGas,
		MaxFeeSOL: q.MaxGas, TotalSOL: q.PayQuantity, FailureCapUSD: cap, ExpiresAt: q.ExpiresAt,
		InsufficientSOL: balance.LessThan(payment.Principal.Add(payment.FeeQuantity)),
	}, nil
}

// Principal covers the fixed merchant receivable. Fee recovery never exceeds
// the network cost, even when the payment token cannot represent a smaller fee.
func merchantCoinAmounts(usd, feeUSD, price decimal.Decimal, decimals int32) (principal, fee decimal.Decimal) {
	principal, remainder := usd.QuoRem(price, decimals)
	if !remainder.IsZero() {
		principal = principal.Add(decimal.New(1, -decimals))
	}
	fee, _ = feeUSD.QuoRem(price, decimals)
	return principal, fee
}

type MerchantSolPayment struct {
	Terms                                 SolDepositTerms
	Principal, FeeQuantity, ChargedFeeUSD decimal.Decimal
}

func (q DepositPreview) MerchantSolPayment() (MerchantSolPayment, error) {
	var empty MerchantSolPayment
	if q.MerchantOrderIdx == "" || q.QuoteIdx != q.SolOrderIdx || !merchantSolAsset(q.AssetID) || q.GasAssetID != SolanaDevnetSOL || q.EstimatedGas != q.MaxGas {
		return empty, errors.New("inconsistent merchant Solana quote")
	}
	price, e1 := decimal.NewFromString(q.USDPerCoin)
	solPrice, e2 := decimal.NewFromString(q.GasUSDPerCoin)
	usd, e3 := decimal.NewFromString(q.TargetUSD)
	gas, e4 := decimal.NewFromString(q.MaxGas)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !price.IsPositive() || !solPrice.IsPositive() || !usd.IsPositive() || !gas.IsPositive() {
		return empty, errors.New("invalid merchant Solana amounts")
	}
	lamports := gas.Shift(9)
	gasUSD := gas.Mul(solPrice)
	if !lamports.IsInteger() || !lamports.BigInt().IsInt64() || gasUSD.String() != q.GasUSD {
		return empty, errors.New("invalid merchant network fee")
	}
	_, isToken := SolanaTokenMint(q.AssetID)
	scale := int32(9)
	if isToken {
		scale = solanaspl.Decimals
	} else if !price.Equal(solPrice) || q.AccountFunding != "" {
		return empty, errors.New("inconsistent native SOL terms")
	}
	principal, fee := merchantCoinAmounts(usd, gasUSD, price, scale)
	total := principal.Add(fee)
	atoms := total.Shift(scale).BigInt()
	if total.String() != q.PayQuantity || !atoms.IsUint64() {
		return empty, errors.New("merchant quantity differs from locked rates")
	}
	terms := SolDepositTerms{MerchantOrderIdx: q.MerchantOrderIdx, Recipient: q.Recipient, FeeLamports: lamports.IntPart()}
	if isToken {
		funding, err := decimal.NewFromString(q.AccountFunding)
		if err != nil {
			return empty, errors.New("invalid platform token account funding")
		}
		fundingLamports := funding.Shift(9)
		if funding.IsNegative() || !fundingLamports.IsInteger() || !fundingLamports.BigInt().IsInt64() || funding.Mul(solPrice).String() != q.AccountFundingUSD {
			return empty, errors.New("invalid platform token account funding")
		}
		terms.TokenAssetID, terms.TokenAtoms, terms.MaxFundingLamports = q.AssetID, atoms.Uint64(), fundingLamports.IntPart()
	} else {
		if !atoms.IsInt64() {
			return empty, errors.New("SOL amount exceeds sponsor authorization range")
		}
		terms.GrossLamports = atoms.Int64()
	}
	return MerchantSolPayment{Terms: terms, Principal: principal, FeeQuantity: fee, ChargedFeeUSD: fee.Mul(price)}, nil
}
