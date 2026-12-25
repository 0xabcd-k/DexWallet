package chainassets

import (
	"context"
	"errors"
	"math/big"
	"regexp"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

// The quote and the two independent wallet signatures cover one exact gap.
// Only an existing receive request may supply a comment.
type tonGap struct {
	memo, atoms string
	expires     int64
}

var tonGapMemo = regexp.MustCompile("^dw:[0-9a-f]{32}$")

func (g *tonGap) body() (*cell.Cell, error) {
	if g.memo == "" {
		return cell.BeginCell().EndCell(), nil
	}
	if !tonGapMemo.MatchString(g.memo) {
		return nil, errors.New("invalid original TON receive reference")
	}
	return wallet.CreateCommentCell(g.memo)
}

func (g *tonGap) preview(asset string, scale int, gas, paid decimal.Decimal, start time.Time, p depositPrices) (DepositPreview, error) {
	n, ok := new(big.Int).SetString(g.atoms, 10)
	if !ok || n.Sign() <= 0 || n.BitLen() > 120 || n.String() != g.atoms || paid.IsNegative() || gas.LessThan(paid) {
		return DepositPreview{}, badTarget("invalid TON shortfall quantity or fee")
	}
	end := min(g.expires-1, p.until.Unix(), start.Add(shortfallQuoteWindow).Unix())
	if end <= start.Unix() {
		return DepositPreview{}, apperror.New(apperror.Conflict, errors.New("expired TON shortfall"))
	}
	return DepositPreview{
		tonGap: g, AssetID: asset, GasAssetID: TONTestnetNative, PayDecimals: scale, GasDecimals: 9, WalletFeePreview: true,
		QuotedAt: start.UnixMilli(), ExpiresAt: end * 1000, PayQuantity: decimal.NewFromBigInt(n, -int32(scale)).String(),
		USDPerCoin: p.pay.String(), GasUSDPerCoin: p.native.String(), EstimatedGas: gas.String(), MaxGas: gas.String(),
	}, nil
}

type TONShortfallPrice struct {
	Terms                                           TONDepositTerms
	GasNano, WalletPaidNano, RelayNano, SurplusNano int64
	TONUSD, AssetUSD, EmulatedHash                  string
	QuotedAt, ValidUntil                            int64
}

func (s *Service) PriceTONShortfall(ctx context.Context, user int64, asset, owner, collector, due, memo string, expires int64) (TONShortfallPrice, error) {
	var price TONShortfallPrice
	if s == nil || !IsTONWithdrawalAsset(asset) || s.quotes.ton[asset] == nil || s.quotes.ton[asset].platform != collector || !s.quotes.tonExecution[asset] {
		return price, apperror.New(apperror.Unprocessable, errors.New("original collection wallet not enabled for TON relay"))
	}
	q, e := s.previewTONDeposit(ctx, user, asset, depositAmount{tonGap: &tonGap{memo, due, expires}}, owner, time.Now)
	if e != nil {
		return price, e
	}
	price = TONShortfallPrice{Terms: *q.TON, QuotedAt: q.QuotedAt / 1000, ValidUntil: q.ExpiresAt / 1000, TONUSD: q.GasUSDPerCoin, AssetUSD: q.USDPerCoin, EmulatedHash: q.EmulatedMessageHash}
	for dest, raw := range map[*int64]string{&price.GasNano: q.MaxGas, &price.WalletPaidNano: q.EstimatedSenderPaidGas, &price.RelayNano: q.RelayAttached, &price.SurplusNano: q.RelaySurplus} {
		if raw == "" && dest == &price.WalletPaidNano && asset == TONTestnetNative {
			continue
		}
		cost, e := decimal.NewFromString(raw)
		nano := cost.Shift(9)
		if e != nil || nano.IsNegative() || !nano.IsInteger() || !nano.BigInt().IsInt64() {
			return price, errors.New("invalid TON shortfall cost")
		}
		*dest = nano.IntPart()
	}
	return price, nil
}

// Reconstitute the W5 relay from the frozen authorization, independently of
// current market rates or the operator's current collector configuration.
func (p TONShortfallPrice) Preview(asset, owner, collector, due, memo string, expires int64) (DepositPreview, error) {
	scale := 9
	if asset == TONDepositTestUSDT {
		scale = tonJettonDecimals
	}
	if !IsTONWithdrawalAsset(asset) || !p.Terms.SeparatePlatformStorage || p.GasNano <= 0 || p.WalletPaidNano < 0 || p.WalletPaidNano > p.GasNano || asset == TONTestnetNative && p.WalletPaidNano != 0 || p.QuotedAt <= 0 || p.QuotedAt >= p.ValidUntil || p.ValidUntil >= int64(p.Terms.ValidUntil) || int64(p.Terms.ValidUntil) > expires {
		return DepositPreview{}, errors.New("inconsistent TON shortfall terms")
	}
	n, ok := new(big.Int).SetString(due, 10)
	if !ok || n.Sign() <= 0 || n.BitLen() > 120 || n.String() != due {
		return DepositPreview{}, badTarget("invalid TON shortfall amount")
	}
	gap := &tonGap{memo, due, expires}
	gas := decimal.New(p.GasNano, -9).String()
	return DepositPreview{
		tonGap: gap, AssetID: asset, PayDecimals: scale, GasAssetID: TONTestnetNative, GasDecimals: 9, WalletFeePreview: true,
		WalletAddress: owner, Recipient: collector, FeePayer: collector, PayQuantity: decimal.NewFromBigInt(n, -int32(scale)).String(),
		TON: &p.Terms, EmulatedMessageHash: p.EmulatedHash, EstimatedGas: gas, MaxGas: gas,
		EstimatedSenderPaidGas: decimal.New(p.WalletPaidNano, -9).String(), RelayAttached: decimal.New(p.RelayNano, -9).String(), RelaySurplus: decimal.New(p.SurplusNano, -9).String(),
		QuotedAt: p.QuotedAt * 1000, ExpiresAt: p.ValidUntil * 1000,
	}, nil
}
