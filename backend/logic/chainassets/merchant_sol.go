package chainassets

import (
	"context"
	"errors"

	"github.com/shopspring/decimal"
)

// The same recent blockhash, sponsor route and rate source as a Devnet SOL
// deposit, with a separate signing purpose and a fixed merchant receivable.
func (s *Service) SupportsMerchantSol() bool {
	return s != nil && s.quotes.solana[SolanaDevnetSOL] != nil && s.quotes.solReviewAfter[SolanaDevnetSOL] > 0
}

func (s *Service) PreviewMerchantSol(ctx context.Context, payer int64, order, usd, wallet string) (DepositPreview, error) {
	if order == "" || !s.SupportsMerchantSol() {
		return DepositPreview{}, badTarget("merchant SOL route unavailable")
	}
	q, err := s.previewSolanaDeposit(ctx, payer, SolanaDevnetSOL, usd, wallet, nil, order)
	if err != nil {
		return q, err
	}
	q.QuoteIdx, q.MaxGas = q.SolOrderIdx, q.EstimatedGas
	_, err = q.MerchantSolTerms()
	return q, err
}

// Check the smallest whole-lamport principal covering the order and the exact
// sponsored fee, independently of the message supplied for signing.
func (q DepositPreview) MerchantSolTerms() (SolDepositTerms, error) {
	var empty SolDepositTerms
	if q.MerchantOrderIdx == "" || q.QuoteIdx != q.SolOrderIdx || q.AssetID != SolanaDevnetSOL || q.GasUSDPerCoin != q.USDPerCoin || q.EstimatedGas != q.MaxGas {
		return empty, errors.New("inconsistent merchant SOL quote")
	}
	total, e1 := decimal.NewFromString(q.PayQuantity)
	fee, e2 := decimal.NewFromString(q.MaxGas)
	usd, e3 := decimal.NewFromString(q.TargetUSD)
	price, e4 := decimal.NewFromString(q.USDPerCoin)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !usd.IsPositive() || !price.IsPositive() || !fee.IsPositive() || fee.Mul(price).String() != q.GasUSD {
		return empty, errors.New("invalid merchant SOL amounts")
	}
	gross, gas := total.Shift(9), fee.Shift(9)
	principal := total.Sub(fee)
	if !gross.IsInteger() || !gas.IsInteger() || !gross.BigInt().IsInt64() || !gas.BigInt().IsInt64() || principal.Mul(price).LessThan(usd) || !principal.Sub(decimal.New(1, -9)).Mul(price).LessThan(usd) {
		return empty, errors.New("merchant SOL principal or fee differs from locked price")
	}
	return SolDepositTerms{MerchantOrderIdx: q.MerchantOrderIdx, Recipient: q.Recipient, GrossLamports: gross.IntPart(), FeeLamports: gas.IntPart()}, nil
}
