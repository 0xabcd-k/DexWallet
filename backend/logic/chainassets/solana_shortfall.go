package chainassets

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/mr-tron/base58"
)

const shortfallQuoteWindow = 60 * time.Second

// One sponsored transfer for exactly the missing SOL. The fixed-size memo
// commits to the original receipt and fee consent without adding a fee transfer.
func SolShortfallMessage(sponsor, wallet, collector, block string, due int64, memo string) ([]byte, error) {
	route, err := newSolanaDepositRoute(SolanaDepositFeeConfig{FeePayer: sponsor, Recipient: collector})
	if err != nil {
		return nil, err
	}
	source, err := depositKey(wallet, true)
	hash, e := base58.Decode(block)
	if err != nil || source == route.payer || source == route.recipient || e != nil || len(hash) != 32 || due <= 0 || len(memo) != len("dw-short:")+64 {
		return nil, errors.New("invalid shortfall transfer")
	}
	return route.nativeMessage(source, hash, uint64(due), memo), nil
}

type SolShortfallPrice struct {
	Sponsor, Blockhash, SOLUSD string
	Fee, ValidUntil            int64
}

func (s *Service) PriceSolShortfall(ctx context.Context, user int64, wallet, collector string, due int64) (SolShortfallPrice, error) {
	var p SolShortfallPrice
	if s == nil || s.quotes.solana[SolanaDevnetSOL] == nil || s.limiter == nil {
		return p, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return p, err
	}
	now := time.Now()
	rates, err := s.depositPrices(ctx, SolanaDevnetSOL, now)
	if err != nil {
		return p, err
	}
	p.SOLUSD, p.ValidUntil = rates.native.String(), min(rates.until.Unix(), now.Add(shortfallQuoteWindow).Unix())
	route := s.quotes.solana[SolanaDevnetSOL]
	p.Sponsor = base58.Encode(route.payer[:])
	block, err := s.LatestSolanaBlock(ctx)
	if err != nil {
		return p, err
	}
	p.Blockhash = block.Blockhash
	// Only the memo hash changes after pricing. Check the exact signed
	// message again before admitting it and before the platform signs.
	msg, err := SolShortfallMessage(p.Sponsor, wallet, collector, p.Blockhash, due, "dw-short:"+strings.Repeat("0", 64))
	if err != nil {
		return p, err
	}
	entry := s.quotes.assets[SolanaDevnetSOL]
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	fee, err := s.messageFee(ctx, entry.network, msg)
	if err != nil {
		return p, err
	}
	if fee == 0 || fee > math.MaxInt64 {
		return p, errors.New("invalid Devnet fee")
	}
	p.Fee = int64(fee)
	return p, nil
}

func (s *Service) CheckSolShortfall(ctx context.Context, msg []byte, wallet, sponsor string, due, fee int64) error {
	if err := s.CheckDevnetDepositFee(ctx, msg, SolDepositTerms{FeeLamports: fee}); err != nil {
		return err
	}
	for _, a := range []struct {
		key    string
		amount int64
	}{{wallet, due}, {sponsor, fee}} {
		var r struct{ Value *uint64 }
		if err := s.devnetRPC(ctx, "getBalance", []any{a.key, map[string]string{"commitment": "confirmed"}}, &r); err != nil {
			return err
		}
		if r.Value == nil {
			return errors.New("missing SOL balance")
		}
		if *r.Value < uint64(a.amount) {
			return apperror.New(apperror.InsufficientBalance, nil)
		}
	}
	return nil
}

// The USD reserve covers fees independently. The SOL principal may be
// smaller than the fee, unlike a deposit that funds its own fee.
func (s *Service) ObserveSolShortfall(ctx context.Context, wire []byte, due, fee int64) (SolDepositObservation, error) {
	if due <= 0 || fee <= 0 {
		return SolDepositObservation{}, errors.New("invalid shortfall amounts")
	}
	return s.observeSolTransfer(ctx, wire, SolDepositTerms{GrossLamports: due, FeeLamports: fee})
}
