package chainassets

import (
	"context"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
)

type WithdrawalTerms struct {
	Rate, NetAtoms, FeeAtoms decimal.Decimal
	RateVersion, RateSource  string
	ExpiresAt                time.Time
	Block                    SolanaBlock
}

// QuoteSolWithdrawal prices the same single-signer transfer that the Devnet payout builder uses.
func (s *Service) QuoteSolWithdrawal(ctx context.Context, user int64, sender, recipient string, total decimal.Decimal) (WithdrawalTerms, error) {
	var empty WithdrawalTerms
	payer, err := depositKey(sender, true)
	if err != nil {
		return empty, err
	}
	dest, err := depositKey(recipient, true)
	if err != nil || sender == recipient {
		return empty, badTarget("expected a different Solana wallet")
	}
	if s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err = s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	now := time.Now()
	prices, err := s.depositPrices(ctx, SolanaDevnetSOL, now)
	if err != nil {
		return empty, err
	}
	gross, _ := total.Shift(9).QuoRem(prices.pay, 0)
	if gross.Sign() <= 0 || !gross.BigInt().IsUint64() {
		return empty, badTarget("unsupported SOL payout amount")
	}
	block, err := s.LatestSolanaBlock(ctx)
	if err != nil {
		return empty, err
	}
	hash, _ := base58.Decode(block.Blockhash)
	n := s.quotes.assets[SolanaDevnetSOL].network
	feeFor := func(amount uint64) (uint64, error) {
		return s.messageFee(ctx, n, solanaspl.NativeMessage(payer[:], dest[:], hash, amount))
	}
	budget := gross.BigInt().Uint64()
	fee, err := feeFor(budget)
	if err != nil {
		return empty, err
	}
	if fee == 0 || fee >= budget {
		return empty, apperror.New(apperror.Unprocessable, fmt.Errorf("fee exceeds withdrawal"))
	}
	net := budget - fee
	exact, err := feeFor(net)
	if err != nil {
		return empty, err
	}
	if exact != fee {
		return empty, apperror.New(apperror.Conflict, fmt.Errorf("network fee changed"))
	}
	var info struct {
		Context struct{ Slot uint64 }
		Value   []*struct {
			Owner      string
			Lamports   *uint64
			Executable *bool
			Space      *uint64
		}
	}
	opts := map[string]string{"encoding": "base64", "commitment": "confirmed"}
	if err = s.rpc(ctx, n, s.endpoints[n.ID], "getMultipleAccounts", []any{[]string{sender, recipient}, opts}, &info); err != nil {
		return empty, err
	}
	if info.Context.Slot == 0 || len(info.Value) != 2 {
		return empty, invalid("invalid withdrawal accounts response")
	}
	for i, a := range info.Value {
		if a == nil {
			continue
		}
		if a.Lamports == nil || a.Executable == nil || a.Space == nil {
			return empty, invalid("incomplete Solana wallet")
		}
		if a.Owner != solanaspl.SystemProgram || *a.Executable || *a.Space != 0 {
			if i == 1 {
				return empty, badTarget("destination must be a system wallet")
			}
			return empty, invalid("invalid platform system wallet")
		}
	}
	var rent *uint64
	if err = s.rpc(ctx, n, s.endpoints[n.ID], "getMinimumBalanceForRentExemption", []any{0, map[string]string{"commitment": "confirmed"}}, &rent); err != nil {
		return empty, err
	}
	if rent == nil || *rent == 0 {
		return empty, invalid("missing account rent")
	}
	treasury := info.Value[0]
	if treasury == nil || *treasury.Lamports < budget || *treasury.Lamports-budget < *rent {
		return empty, apperror.New(apperror.ServiceUnavailable, fmt.Errorf("insufficient Devnet treasury balance"))
	}
	if net < *rent && (info.Value[1] == nil || *info.Value[1].Lamports < *rent-net) {
		return empty, badTarget("destination below rent minimum")
	}
	expires := now.Add(depositPreviewTTL)
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !time.Now().Before(expires) {
		return empty, apperror.New(apperror.Conflict, fmt.Errorf("expired quote"))
	}
	return WithdrawalTerms{prices.pay, decimal.NewFromUint64(net), decimal.NewFromUint64(fee), prices.version, prices.source, expires.UTC().Truncate(time.Millisecond), block}, nil
}

func CheckSolWithdrawalTreasury(publicAddress string) error {
	_, err := depositKey(publicAddress, true)
	return err
}
