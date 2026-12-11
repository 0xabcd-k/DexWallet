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

type SolReturnTransfer struct {
	Block         SolanaBlock
	BlockhashSlot int64
	Message       []byte
	Fee           int64
}

// A return fixes the recipient's full SOL amount. The single-signer fee is extra.
func (s *Service) SolReturnTransfer(ctx context.Context, sender, recipient, atoms string) (SolReturnTransfer, error) {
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
	if err != nil || qty == 0 || src == dst || strconv.FormatUint(qty, 10) != atoms {
		return empty, errors.New("invalid native SOL return")
	}
	block, slot, err := s.latestSolanaBlockContext(ctx)
	if err != nil {
		return empty, err
	}
	if slot <= 0 {
		return empty, errors.New("missing refund blockhash slot")
	}
	hash, _ := base58.Decode(block.Blockhash)
	msg := solanaspl.NativeMessage(src[:], dst[:], hash, qty)
	for _, n := range s.networks {
		if n.ID != SolanaDevnet || !n.Enabled {
			continue
		}
		fee, e := s.messageFee(ctx, n, msg)
		if e != nil {
			return empty, e
		}
		if fee == 0 || fee > math.MaxInt64 || qty > math.MaxUint64-fee {
			return empty, errors.New("invalid SOL return fee")
		}
		if e = s.withdrawalNativeFunds(ctx, n, sender, recipient, qty+fee, qty); e != nil {
			return empty, e
		}
		return SolReturnTransfer{block, slot, msg, int64(fee)}, nil
	}
	return empty, errors.New("Devnet route required")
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
	transfer, err := s.SolReturnTransfer(ctx, sender, recipient, atoms)
	if err != nil {
		return out, err
	}
	fee := transfer.Fee
	out = SolReturnQuote{Rate: prices.native, USD: decimal.New(fee, -9).Mul(prices.native).Truncate(2), Fee: fee, Expires: now.Add(depositPreviewTTL)}
	if prices.until.Before(out.Expires) {
		out.Expires = prices.until
	}
	return out, nil
}
