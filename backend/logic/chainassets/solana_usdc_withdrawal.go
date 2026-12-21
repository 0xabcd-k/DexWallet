package chainassets

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/shopspring/decimal"
)

// SolanaTestUSDTWithdrawalAssetID identifies the priced test mint without
// requiring a merchant checkout or deposit execution route.
func (s *Service) SolanaTestUSDTWithdrawalAssetID() string {
	id := SolanaDevnetTestUSDTPrefix + s.endpoints[SolanaDevnet].TestUSDTContract
	if _, ok := s.quotes.assets[id]; !ok {
		return ""
	}
	return id
}

// QuoteWithdrawal includes the recipient-specific cost of the exact payout.
func (s *Service) QuoteWithdrawal(ctx context.Context, user int64, assetID, sender, recipient string, total decimal.Decimal) (WithdrawalTerms, error) {
	if assetID == TRONNileTRX {
		q, err := s.PreviewNileTRXWithdrawal(ctx, user, sender, recipient, total)
		if err != nil {
			return WithdrawalTerms{}, err
		}
		return WithdrawalTerms{ActivationFeeSun: q.ActivationFeeSun, Rate: q.USDPerTRX, NetAtoms: q.NetTRX.Shift(6), FeeAtoms: q.FeeBudgetTRX.Shift(6), FirstReceiptFeeAtoms: q.FirstReceiptFeeTRX.Shift(6), EstimatedFeeAtoms: q.EstimatedFeeTRX.Shift(6), RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt}, nil
	}
	if assetID == baseusdc.AssetID {
		q, err := s.QuoteBaseUSDCWithdrawal(ctx, user, sender, recipient, total)
		if err != nil {
			return WithdrawalTerms{}, err
		}
		return WithdrawalTerms{Rate: q.USDPerUSDC, GasRate: q.USDPerETH, NetAtoms: q.NetAtoms, FeeAtoms: q.FeeBudgetWei, FirstReceiptFeeAtoms: q.FirstReceiptFeeWei, EstimatedFeeAtoms: q.EstimatedFeeWei, RateVersion: q.RateVersion, RateSource: q.RateSource, ExpiresAt: q.ExpiresAt}, nil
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
	t, balance, funding, err := s.tokenPayoutAccounts(ctx, n, t)
	if err != nil {
		return empty, err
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
	if fee == 0 {
		return empty, invalid("missing SPL withdrawal fee")
	}
	if fee > math.MaxUint64-funding {
		return empty, invalid("SPL withdrawal costs overflow")
	}
	cost := decimal.NewFromUint64(fee + funding).Shift(-9).Mul(prices.native)
	net, _ := total.Sub(cost).Shift(solanaspl.Decimals).QuoRem(prices.pay, 0)
	if !net.IsPositive() {
		return empty, apperror.New(apperror.WithdrawalBudgetTooLow, errors.New("SPL network and ATA costs exhaust withdrawal"))
	}
	if !net.BigInt().IsUint64() {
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
	if err = s.withdrawalNativeFunds(ctx, n, sender, recipient, fee+funding, 0); err != nil {
		return empty, err
	}
	expires := now.Add(depositPreviewTTL)
	if prices.until.Before(expires) {
		expires = prices.until
	}
	if !time.Now().Before(expires) {
		return empty, apperror.New(apperror.Conflict, errors.New("expired token withdrawal quote"))
	}
	return WithdrawalTerms{Rate: prices.pay, GasRate: prices.native, NetAtoms: net, FeeAtoms: decimal.NewFromUint64(fee), CreateATA: t.CreateATA, FirstReceiptFeeAtoms: decimal.NewFromUint64(funding), RateSource: prices.source, RateVersion: prices.version, ExpiresAt: expires.UTC().Truncate(time.Millisecond), Block: block}, nil
}

// An ATA address may already contain SOL before the token account is initialized.
func withdrawalATAState(raw json.RawMessage, owner, mint string) (bool, uint64, error) {
	if string(raw) == "null" {
		return true, 0, nil
	}
	var a struct {
		Owner           string
		Executable      *bool
		Space, Lamports *uint64
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return false, 0, invalid("invalid ATA account")
	}
	if a.Owner == solanaspl.SystemProgram && a.Executable != nil && !*a.Executable && a.Space != nil && *a.Space == 0 && a.Lamports != nil {
		return true, *a.Lamports, nil
	}
	if _, err := solanaTokenBalance(raw, owner, mint); err != nil {
		return false, 0, badTarget("recipient token account is unusable")
	}
	return false, 0, nil
}

// Check the exact source and destination ATAs in one snapshot. Only the
// additional lamports needed after existing prefunding are chargeable.
func (s *Service) tokenPayoutAccounts(ctx context.Context, n Network, t solanaspl.Transfer) (solanaspl.Transfer, uint64, uint64, error) {
	var snapshot struct {
		Context struct{ Slot uint64 }
		Value   []json.RawMessage
	}
	if err := s.rpc(ctx, n, s.endpoints[n.ID], "getMultipleAccounts", []any{[]string{t.SourceATA, t.DestinationATA}, map[string]string{"encoding": "jsonParsed", "commitment": "confirmed"}}, &snapshot); err != nil {
		return t, 0, 0, err
	}
	if snapshot.Context.Slot == 0 || len(snapshot.Value) != 2 {
		return t, 0, 0, invalid("incomplete token withdrawal accounts")
	}
	var funding uint64
	var prefund uint64
	var err error
	t.CreateATA, prefund, err = withdrawalATAState(snapshot.Value[1], t.Recipient, t.Mint)
	if err != nil {
		return t, 0, 0, err
	}
	if t.CreateATA {
		err = s.rpc(ctx, n, s.endpoints[n.ID], "getMinimumBalanceForRentExemption", []any{legacyTokenAccountSize, map[string]string{"commitment": "confirmed"}}, &funding)
		if err != nil {
			return t, 0, 0, err
		}
		if funding == 0 || funding > math.MaxInt64 {
			return t, 0, 0, invalid("invalid withdrawal ATA rent")
		}
		funding -= min(funding, prefund)
	}

	balance, err := solanaTokenBalance(snapshot.Value[0], t.Sender, t.Mint)
	if err != nil {
		return t, 0, 0, apperror.New(apperror.ServiceUnavailable, err)
	}
	return t, balance, funding, nil
}
