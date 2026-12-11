package chainassets

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
)

// A return fixes the recipient's full SOL amount. The single-signer fee is extra.
func (s *Service) SolReturnTransfer(ctx context.Context, sender, recipient, atoms string) (SolanaBlock, []byte, int64, error) {
	var empty SolanaBlock
	src, err := depositKey(sender, true)
	if err != nil {
		return empty, nil, 0, err
	}
	dst, err := depositKey(recipient, true)
	if err != nil {
		return empty, nil, 0, err
	}
	qty, err := strconv.ParseUint(atoms, 10, 64)
	if err != nil || qty == 0 || src == dst || strconv.FormatUint(qty, 10) != atoms {
		return empty, nil, 0, errors.New("invalid native SOL return")
	}
	block, err := s.LatestSolanaBlock(ctx)
	if err != nil {
		return empty, nil, 0, err
	}
	hash, _ := base58.Decode(block.Blockhash)
	msg := solanaspl.NativeMessage(src[:], dst[:], hash, qty)
	for _, n := range s.networks {
		if n.ID != SolanaDevnet || !n.Enabled {
			continue
		}
		fee, e := s.messageFee(ctx, n, msg)
		if e != nil {
			return empty, nil, 0, e
		}
		if fee == 0 || fee > math.MaxInt64 || qty > math.MaxUint64-fee {
			return empty, nil, 0, errors.New("invalid SOL return fee")
		}
		if e = s.withdrawalNativeFunds(ctx, n, sender, recipient, qty+fee, qty); e != nil {
			return empty, nil, 0, e
		}
		return block, msg, int64(fee), nil
	}
	return empty, nil, 0, errors.New("Devnet route required")
}

type SolReturnQuote struct {
	Rate, USD decimal.Decimal
	Fee       int64
	Expires   time.Time
}

func (s *Service) QuoteSolReturn(ctx context.Context, user int64, sender, recipient, atoms string) (SolReturnQuote, error) {
	var out SolReturnQuote
	if !s.SupportsMerchantSol(SolanaDevnetSOL) || s.limiter == nil {
		return out, errors.New("Devnet merchant quotes unavailable")
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return out, err
	}
	now := time.Now()
	prices, err := s.depositPrices(ctx, SolanaDevnetSOL, now)
	if err != nil {
		return out, err
	}
	_, _, fee, err := s.SolReturnTransfer(ctx, sender, recipient, atoms)
	if err != nil {
		return out, err
	}
	out = SolReturnQuote{Rate: prices.native, USD: decimal.New(fee, -9).Mul(prices.native).Truncate(2), Fee: fee, Expires: now.Add(depositPreviewTTL)}
	if prices.until.Before(out.Expires) {
		out.Expires = prices.until
	}
	return out, nil
}
