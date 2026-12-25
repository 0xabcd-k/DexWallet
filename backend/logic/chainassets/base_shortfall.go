package chainassets

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
)

type BaseShortfallPrice struct {
	FeeCapWei, ETHUSD, AssetUSD       string
	QuotedAt, ValidUntil, ValidBefore int64
}

// Use the fee snapshot for the original collector, without converting the
// principal through USD or adding a token-denominated fee to the gap.
func (s *Service) PriceBaseShortfall(ctx context.Context, user int64, asset, wallet, collector, due string, deadline int64) (BaseShortfallPrice, error) {
	var p BaseShortfallPrice
	collector, err := NormalizeBaseAddress(collector)
	if err != nil || !s.SupportsMerchantBase(asset) || s.limiter == nil || s.quotes.base[asset].FeePayer != collector {
		return p, apperror.New(apperror.Unprocessable, errors.New("original collector is not the Base redeemer"))
	}
	atoms, ok := new(big.Int).SetString(due, 10)
	wallet, err = NormalizeBaseAddress(wallet)
	if err != nil || wallet == collector || !ok || atoms.Sign() <= 0 || atoms.BitLen() > 256 {
		return p, apperror.New(apperror.InvalidArgument, err)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return p, err
	}
	now := time.Now()
	rates, err := s.depositPrices(ctx, asset, now)
	if err != nil {
		return p, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	entry := s.quotes.assets[asset]
	node, err := s.currentBaseFeeBlock(ctx, entry.network)
	if err != nil {
		return p, err
	}
	route := *s.quotes.base[asset]
	if asset == BaseSepoliaETH {
		route.unsignedSize = merchantETHUnsignedSize
	}
	budget, err := node.baseDepositEstimate(entry, &route, wallet)
	if err != nil {
		return p, err
	}
	if budget.balance.Cmp(atoms) < 0 {
		return p, apperror.New(apperror.InsufficientBalance, nil)
	}
	cap := new(big.Int).Add(budget.execution, budget.dataFee)
	cap.Add(cap, budget.operator)
	if cap.Sign() <= 0 || cap.BitLen() > 256 || budget.sponsorBalance.ToInt().Cmp(cap) < 0 {
		return p, apperror.New(apperror.ServiceUnavailable, errors.New("invalid or unfunded Base fee budget"))
	}
	until := min(deadline-1, rates.until.Unix(), node.block.expiresAt().Unix(), now.Add(shortfallQuoteWindow).Unix())
	before := min(deadline, time.Unix(until, 0).Add(s.quotes.baseExecutionWindow(asset)).Unix())
	if until <= time.Now().Unix() || before <= until {
		return p, apperror.New(apperror.Conflict, errors.New("Base shortfall expired"))
	}
	return BaseShortfallPrice{cap.String(), rates.native.String(), rates.pay.String(), now.Unix(), until, before}, nil
}

// Construct only the sponsor-redeemable authorization. The nonce commits to
// the original request, receipt, exact amount, fee consent and signing window.
func BaseShortfallPreview(asset, wallet, collector, attempt, due string, nonce [32]byte, p BaseShortfallPrice) (DepositPreview, error) {
	var q DepositPreview
	route, err := baseExecutionTerms(asset)
	if err != nil {
		return q, err
	}
	atoms, ok := new(big.Int).SetString(due, 10)
	cap, valid := new(big.Int).SetString(p.FeeCapWei, 10)
	if !ok || !valid || atoms.Sign() <= 0 || atoms.BitLen() > 256 || cap.Sign() <= 0 || cap.BitLen() > 256 || nonce == [32]byte{} || p.QuotedAt <= 0 || p.QuotedAt >= p.ValidUntil || p.ValidUntil >= p.ValidBefore {
		return q, errors.New("invalid Base shortfall terms")
	}
	gas := decimal.NewFromBigInt(cap, -18).String()
	return DepositPreview{
		AssetID: asset, WalletAddress: wallet, Recipient: collector, FeePayer: collector,
		PayQuantity: decimal.NewFromBigInt(atoms, -route.decimals).String(),
		QuoteIdx:    attempt, QuotedAt: p.QuotedAt * 1000, ExpiresAt: p.ValidUntil * 1000, BaseValidBefore: p.ValidBefore,
		GasAssetID: BaseSepoliaETH, MaxGas: gas, EstimatedGas: gas, WalletFeePreview: true, baseShortfallNonce: nonce,
	}, nil
}
