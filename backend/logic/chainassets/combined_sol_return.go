package chainassets

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
)

type SolReturnTransfer struct {
	Block         SolanaBlock
	BlockhashSlot int64
	Message       []byte
	Fee           int64
	Funding       int64
	CreateATA     bool
}

// TreasuryMoveFees checks the same on-chain funds and rent as an outgoing
// transfer. Only estimates are returned. No message leaves this boundary.
func (s *Service) TreasuryMoveFees(ctx context.Context, asset, sender, recipient, atoms string) (fee, funding int64, err error) {
	if s.limiter == nil {
		return 0, 0, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err = s.limiter.Allow(ctx, treasurySubject); err != nil {
		return 0, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	plan, err := s.SolReturnTransfer(ctx, asset, sender, recipient, atoms)
	if err != nil {
		return 0, 0, apperror.New(apperror.ServiceUnavailable, err)
	}
	return plan.Fee, plan.Funding, nil
}

// A return fixes the full incoming quantity. SOL fees and ATA funding are separate.
func (s *Service) SolReturnTransfer(ctx context.Context, asset, sender, recipient, atoms string) (SolReturnTransfer, error) {
	return s.solReturnTransfer(ctx, asset, sender, recipient, atoms, false)
}

var ErrSurplusTooSmall = errors.New("SOL surplus does not cover network fee")

// SOL surplus refunds may fund exactly one network fee from the remaining
// amount. Requote the actual net message under the same blockhash.
func (s *Service) SolSurplusTransfer(ctx context.Context, sender, recipient, remaining string, deductFee bool) (SolReturnTransfer, error) {
	return s.solReturnTransfer(ctx, SolanaDevnetSOL, sender, recipient, remaining, deductFee)
}

func (s *Service) solReturnTransfer(ctx context.Context, asset, sender, recipient, atoms string, deductFee bool) (SolReturnTransfer, error) {
	var empty SolReturnTransfer
	src, err := depositKey(sender, true)
	if err != nil {
		return empty, err
	}
	dst, err := depositKey(recipient, true)
	if err != nil {
		return empty, err
	}
	qty, err := strconv.ParseUint(atoms, 10, 64)
	if err != nil || qty == 0 || !merchantSolAsset(asset) || src == dst || strconv.FormatUint(qty, 10) != atoms {
		return empty, errors.New("invalid Devnet return")
	}
	mint, token := SolanaTokenMint(asset)
	if token && asset != SolanaDevnetUSDC && mint != s.endpoints[SolanaDevnet].TestUSDTContract {
		return empty, errors.New("Devnet return mint differs from configured test USDT")
	}
	block, slot, err := s.latestSolanaBlockContext(ctx)
	if err != nil {
		return empty, err
	}
	if slot <= 0 {
		return empty, errors.New("missing refund blockhash slot")
	}
	for _, n := range s.networks {
		if n.ID != SolanaDevnet || !n.Enabled {
			continue
		}
		out := SolReturnTransfer{Block: block, BlockhashSlot: slot}
		native := qty
		if token {
			t, err := solanaspl.New(sender, recipient, mint, atoms, false)
			if err != nil {
				return empty, err
			}
			t, balance, funding, err := s.tokenPayoutAccounts(ctx, n, t)
			if err != nil {
				return empty, err
			}
			if balance < qty {
				return empty, errors.New("insufficient Devnet tokens for full refund")
			}
			out.Funding, out.CreateATA = int64(funding), t.CreateATA
			out.Message, err = t.Message(block.Blockhash)
			if err != nil {
				return empty, err
			}
			native = 0
		} else {
			hash, _ := base58.Decode(block.Blockhash)
			out.Message = solanaspl.NativeMessage(src[:], dst[:], hash, qty)
		}
		fee, e := s.messageFee(ctx, n, out.Message)
		if e != nil {
			return empty, e
		}
		if deductFee {
			if native <= fee {
				return empty, ErrSurplusTooSmall
			}
			native -= fee
			hash, _ := base58.Decode(block.Blockhash)
			out.Message = solanaspl.NativeMessage(src[:], dst[:], hash, native)
			exact, err := s.messageFee(ctx, n, out.Message)
			if err != nil {
				return empty, err
			}
			if exact != fee {
				return empty, errors.New("SOL network fee changed during quote")
			}
		}
		if fee == 0 || fee > math.MaxInt64 || native > math.MaxUint64-fee {
			return empty, errors.New("invalid SOL return fee")
		}
		if e = s.withdrawalNativeFunds(ctx, n, sender, recipient, native+fee+uint64(out.Funding), native); e != nil {
			return empty, e
		}
		out.Fee = int64(fee)
		return out, nil
	}
	return empty, errors.New("Devnet route required")
}

// SurplusSponsor uses the configured Devnet SOL route and the same per-user
// RPC budget as checkout. The payer cannot supply a platform address.
func (s *Service) SurplusSponsor(ctx context.Context, userID int64, asset string) (string, error) {
	if !s.SupportsMerchantSol(asset) || s.limiter == nil {
		return "", apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, userID); err != nil {
		return "", err
	}
	return base58.Encode(s.quotes.solana[asset].payer[:]), nil
}

// Use the same price feed and freshness window as other merchant returns.
// Only the original overpayment funds the fee, so no USD debit is quoted.
func (s *Service) SurplusTokenQuote(ctx context.Context, asset, sender, recipient, atoms string) (SolReturnQuote, error) {
	if _, token := SolanaTokenMint(asset); !token || !s.SupportsMerchantSol(asset) || sender != base58.Encode(s.quotes.solana[asset].payer[:]) {
		return SolReturnQuote{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	return s.priceSolReturn(ctx, asset, sender, recipient, atoms)
}

type SolReturnQuote struct {
	AssetRate, Rate, USD, FundingUSD decimal.Decimal
	Funding                          int64
	Fee                              int64
	Expires                          time.Time
}

func (s *Service) QuoteSolReturn(ctx context.Context, user int64, asset, sender, recipient, atoms string) (SolReturnQuote, error) {
	var out SolReturnQuote
	if !s.SupportsMerchantSol(asset) || s.limiter == nil {
		return out, errors.New("Devnet merchant quotes unavailable")
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return out, err
	}
	return s.priceSolReturn(ctx, asset, sender, recipient, atoms)
}

func (s *Service) priceSolReturn(ctx context.Context, asset, sender, recipient, atoms string) (SolReturnQuote, error) {
	var out SolReturnQuote
	now := time.Now()
	prices, err := s.depositPrices(ctx, asset, now)
	if err != nil {
		return out, err
	}
	transfer, err := s.SolReturnTransfer(ctx, asset, sender, recipient, atoms)
	if err != nil {
		return out, err
	}
	fee := transfer.Fee
	out = SolReturnQuote{AssetRate: prices.pay, Rate: prices.native, USD: decimal.New(fee, -9).Mul(prices.native).Truncate(2), Fee: fee, Funding: transfer.Funding, FundingUSD: decimal.New(transfer.Funding, -9).Mul(prices.native).Truncate(2), Expires: now.Add(depositPreviewTTL)}
	if prices.until.Before(out.Expires) {
		out.Expires = prices.until
	}
	return out, nil
}
