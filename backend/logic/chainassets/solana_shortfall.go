package chainassets

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
)

const shortfallQuoteWindow = 60 * time.Second

// The wallet pays exactly the original asset gap. Both token accounts
// must still exist. No shortfall transaction can fund an ATA.
type SolShortfallTransfer struct {
	AssetID, Wallet, Collector string
	Atoms                      uint64
}

func (t SolShortfallTransfer) token() (solanaspl.Transfer, error) {
	mint, ok := SolanaTokenMint(t.AssetID)
	if !ok {
		return solanaspl.Transfer{}, errors.New("unsupported shortfall token")
	}
	return solanaspl.New(t.Wallet, t.Collector, mint, strconv.FormatUint(t.Atoms, 10), false)
}

func (t SolShortfallTransfer) Message(sponsor, block, memo string) ([]byte, error) {
	if len(memo) != len("dw-short:")+64 || t.Atoms == 0 {
		return nil, errors.New("invalid shortfall transfer")
	}
	if t.AssetID != SolanaDevnetSOL {
		token, err := t.token()
		if err != nil {
			return nil, err
		}
		return token.SponsoredMemoMessage(block, sponsor, memo)
	}
	route, err := newSolanaDepositRoute(SolanaDepositFeeConfig{FeePayer: sponsor, Recipient: t.Collector})
	if err != nil {
		return nil, err
	}
	source, err := depositKey(t.Wallet, true)
	hash, e := base58.Decode(block)
	if err != nil || source == route.payer || source == route.recipient || e != nil || len(hash) != 32 || t.Atoms > math.MaxInt64 {
		return nil, errors.New("invalid shortfall transfer")
	}
	return route.nativeMessage(source, hash, t.Atoms, memo), nil
}

type SolShortfallPrice struct {
	Sponsor, Blockhash, SOLUSD, TokenUSD string
	Fee, ValidUntil                      int64
}

func (s *Service) PriceSolShortfall(ctx context.Context, user int64, t SolShortfallTransfer) (SolShortfallPrice, error) {
	var p SolShortfallPrice
	if s == nil || s.quotes.solana[t.AssetID] == nil || s.limiter == nil {
		return p, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return p, err
	}
	now := time.Now()
	rates, err := s.depositPrices(ctx, t.AssetID, now)
	if err != nil {
		return p, err
	}
	p.SOLUSD, p.ValidUntil = rates.native.String(), min(rates.until.Unix(), now.Add(shortfallQuoteWindow).Unix())
	if t.AssetID != SolanaDevnetSOL {
		p.TokenUSD = rates.pay.String()
	}
	route := s.quotes.solana[t.AssetID]
	p.Sponsor = base58.Encode(route.payer[:])
	block, err := s.LatestSolanaBlock(ctx)
	if err != nil {
		return p, err
	}
	p.Blockhash = block.Blockhash
	// Only the memo hash changes after pricing. Check the exact signed
	// message again before admitting it and before the platform signs.
	msg, err := t.Message(p.Sponsor, p.Blockhash, "dw-short:"+strings.Repeat("0", 64))
	if err != nil {
		return p, err
	}
	entry := s.quotes.assets[t.AssetID]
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

func (s *Service) CheckSolShortfall(ctx context.Context, msg []byte, t SolShortfallTransfer, sponsor string, fee int64) error {
	if err := s.CheckDevnetDepositFee(ctx, msg, SolDepositTerms{FeeLamports: fee}); err != nil {
		return err
	}
	if err := s.checkShortfallSOL(ctx, sponsor, uint64(fee)); err != nil {
		return err
	}
	if t.AssetID == SolanaDevnetSOL {
		return s.checkShortfallSOL(ctx, t.Wallet, t.Atoms)
	}
	token, err := t.token()
	if err != nil {
		return err
	}
	err = s.CheckSolanaTokenAccounts(ctx, token)
	switch {
	case errors.Is(err, errInsufficientTokens):
		return apperror.New(apperror.InsufficientBalance, err)
	case errors.Is(err, errMissingTokenAccount):
		return apperror.New(apperror.Conflict, err)
	default:
		return err
	}
}

func (s *Service) checkShortfallSOL(ctx context.Context, key string, amount uint64) error {
	var r struct{ Value *uint64 }
	if err := s.devnetRPC(ctx, "getBalance", []any{key, map[string]string{"commitment": "confirmed"}}, &r); err != nil {
		return err
	}
	if r.Value == nil {
		return errors.New("missing SOL balance")
	}
	if *r.Value < amount {
		return apperror.New(apperror.InsufficientBalance, nil)
	}
	return nil
}

// The USD reserve covers fees independently. The SOL principal may be
// smaller than the fee, unlike a deposit that funds its own fee.
func (s *Service) ObserveSolShortfall(ctx context.Context, wire []byte, t SolShortfallTransfer, fee int64) (SolDepositObservation, error) {
	if t.Atoms == 0 || fee <= 0 {
		return SolDepositObservation{}, errors.New("invalid shortfall amounts")
	}
	if t.AssetID != SolanaDevnetSOL {
		return s.ObserveSolDeposit(ctx, wire, SolDepositTerms{Recipient: t.Collector, TokenAssetID: t.AssetID, TokenAtoms: t.Atoms, FeeLamports: fee})
	}
	if t.Atoms > math.MaxInt64 {
		return SolDepositObservation{}, errors.New("invalid shortfall lamports")
	}
	return s.observeSolTransfer(ctx, wire, SolDepositTerms{GrossLamports: int64(t.Atoms), FeeLamports: fee})
}
