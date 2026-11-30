package chainassets

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

// QuoteWithdrawal uses the exact one-signer message and never creates an ATA.
func (s *Service) QuoteWithdrawal(ctx context.Context, user int64, assetID, sender, recipient string, total decimal.Decimal) (WithdrawalTerms, error) {
	if assetID == TRONNileTRX {
		q, err := s.PreviewNileTRXWithdrawal(ctx, user, sender, recipient, total)
		if err != nil {
			return WithdrawalTerms{}, err
		}
		return WithdrawalTerms{Rate: q.USDPerTRX, NetAtoms: q.NetTRX.Shift(6), FeeAtoms: q.FeeBudgetTRX.Shift(6), EstimatedFeeAtoms: q.EstimatedFeeTRX.Shift(6), RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt}, nil
	}
	if assetID == baseusdc.AssetID {
		q, err := s.QuoteBaseUSDCWithdrawal(ctx, user, sender, recipient, total)
		if err != nil {
			return WithdrawalTerms{}, err
		}
		return WithdrawalTerms{Rate: q.USDPerUSDC, GasRate: q.USDPerETH, NetAtoms: q.NetAtoms, FeeAtoms: q.FeeBudgetWei, EstimatedFeeAtoms: q.EstimatedFeeWei, RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt}, nil
	}
	if assetID == BaseSepoliaETH {
		q, err := s.QuoteBaseETHWithdrawal(ctx, user, sender, recipient, total)
		if err != nil {
			return WithdrawalTerms{}, err
		}
		return WithdrawalTerms{Rate: q.USDPerETH, NetAtoms: q.NetWei, FeeAtoms: q.FeeBudgetWei, EstimatedFeeAtoms: q.EstimatedFeeWei, RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt}, nil
	}
	if assetID == SolanaDevnetSOL {
		return s.QuoteSolWithdrawal(ctx, user, sender, recipient, total)
	}
	var empty WithdrawalTerms
	mint, ok := SolanaTokenMint(assetID)
	if !ok || (assetID != SolanaDevnetUSDC && mint != s.endpoints[SolanaDevnet].TestUSDTContract) || sender == recipient || !total.IsPositive() {
		return empty, badTarget("unsupported withdrawal")
	}
	if _, err := depositKey(recipient, true); err != nil {
		return empty, err
	}
	if _, err := depositKey(sender, true); err != nil {
		return empty, err
	}
	if s.limiter == nil {
		return empty, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err := s.limiter.Allow(ctx, user); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	now := time.Now()
	prices, err := s.depositPrices(ctx, assetID, now)
	if err != nil {
		return empty, err
	}
	block, err := s.LatestSolanaBlock(ctx)
	if err != nil {
		return empty, err
	}
	n := s.quotes.assets[assetID].network
	t, err := solanaspl.New(sender, recipient, mint, "1", false)
	if err != nil {
		return empty, badTarget(err.Error())
	}
	// Observe both derived ATAs in one slot. A missing destination is a user-actionable rejection.
	var snapshot struct {
		Context struct{ Slot uint64 }
		Value   []json.RawMessage
	}
	if err = s.rpc(ctx, n, s.endpoints[n.ID], "getMultipleAccounts", []any{[]string{t.SourceATA, t.DestinationATA}, map[string]string{"encoding": "jsonParsed", "commitment": "confirmed"}}, &snapshot); err != nil {
		return empty, err
	}
	if snapshot.Context.Slot == 0 || len(snapshot.Value) != 2 {
		return empty, invalid("incomplete token withdrawal accounts")
	}
	if string(snapshot.Value[1]) == "null" {
		code := apperror.WithdrawalUsdcAccountRequired
		if assetID != SolanaDevnetUSDC {
			code = apperror.WithdrawalTestUsdtAccountRequired
		}
		return empty, apperror.New(code, nil)
	}
	if _, err = solanaTokenBalance(snapshot.Value[1], recipient, t.Mint); err != nil {
		return empty, badTarget("recipient token account is unusable")
	}
	balance, err := solanaTokenBalance(snapshot.Value[0], sender, t.Mint)
	if err != nil {
		return empty, apperror.New(apperror.ServiceUnavailable, err)
	}
	feeFor := func(transfer solanaspl.Transfer) (uint64, error) {
		msg, e := transfer.Message(block.Blockhash)
		if e != nil {
			return 0, e
		}
		return s.messageFee(ctx, n, msg)
	}
	fee, err := feeFor(t)
	if err != nil {
		return empty, err
	}
	cost := decimal.NewFromUint64(fee).Shift(-9).Mul(prices.native)
	net, _ := total.Sub(cost).Shift(solanaspl.Decimals).QuoRem(prices.pay, 0)
	if fee == 0 || !net.IsPositive() || !net.BigInt().IsUint64() {
		return empty, apperror.New(apperror.Unprocessable, errors.New("unsupported token amount after network fee"))
	}
	t.Amount = net.BigInt().Uint64()
	if t.Amount > balance {
		return empty, apperror.New(apperror.ServiceUnavailable, errors.New("insufficient platform token balance"))
	}
	exact, err := feeFor(t)
	if err != nil {
		return empty, err
	}
	if exact != fee {
		return empty, apperror.New(apperror.Conflict, errors.New("token transfer fee changed"))
	}
	if err = s.withdrawalNativeFunds(ctx, n, sender, recipient, fee, 0); err != nil {
		return empty, err
	}
	expires := now.Add(depositPreviewTTL)
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !time.Now().Before(expires) {
		return empty, apperror.New(apperror.Conflict, errors.New("expired token withdrawal quote"))
	}
	return WithdrawalTerms{Rate: prices.pay, GasRate: prices.native, NetAtoms: net, FeeAtoms: decimal.NewFromUint64(fee), RateSource: prices.source, RateVersion: prices.version, ExpiresAt: expires.UTC().Truncate(time.Millisecond), Block: block}, nil
}
