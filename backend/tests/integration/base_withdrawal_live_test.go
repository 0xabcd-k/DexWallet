//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/internal/sendprobe"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const baseWithdrawalTreasury = "0xa59c992aa84657df4ebff6f04e11a1632f6db1fa"
const baseWithdrawalWallet = "0xecd14f7586f5053cecae148ae26309c2277d86a8"

// Reopening the same registered database resumes its one order and hash, even
// across a crash after broadcast. Only the explicit testnet invocation uses a key.
func TestBaseETHWithdrawalSepoliaRoundTrip(t *testing.T) {
	baseWithdrawalRoundTrip(t, chainassets.BaseSepoliaETH, "DEXWALLET_TEST_BASE_WITHDRAWAL_STATE", "wd_base_eth", "5.00", wd.BaseETHFeeRule)
}
func TestBaseUSDCWithdrawalSepoliaRoundTrip(t *testing.T) {
	baseWithdrawalRoundTrip(t, baseusdc.AssetID, "DEXWALLET_TEST_BASE_USDC_WITHDRAWAL_STATE", "wd_base_usdc", "0.05", wd.BaseUSDCFeeRule)
}
func baseWithdrawalRoundTrip(t *testing.T, asset, stateEnv, label, total, rule string) {
	t.Helper()
	state := os.Getenv(stateEnv)
	if state == "" {
		t.Skip("explicit Base Sepolia isolated round trip")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 27*time.Minute)
	defer cancel()
	db, err := sendprobe.OpenSendDatabase(state, label, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	token := asset == baseusdc.AssetID
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "10000", EstimatedGas: "0"}}
	if token {
		rates[0].USDPerCoin = "2000"
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "0.98", EstimatedGas: "0"})
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://sepolia.base.org"}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "base-withdrawal-live", AsOf: now - 10, ValidUntil: now + 900, Assets: rates}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	cfg := &wd.Config{EnableBaseETH: !token, EnableBaseUSDC: token, BaseETHPreviewTreasury: baseWithdrawalTreasury, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	s, tx := fundedWithdrawalService(t, db.DB, chain, cfg)
	id := originalWithdrawalAmount(t, db.DB, s, asset, baseWithdrawalWallet, rule, total)
	conn := sqlx.NewSqlConnFromDB(db.DB)
	rc := chainreceipt.NewBase(conn, tx, chain)
	out, err := chainsend.NewBase(conn, baseWithdrawalTreasury, chain, rc)
	if err != nil {
		t.Fatal(err)
	}
	out.WithWithdrawalSettlement(s.SettleBase)
	r, err := s.Detail(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	gross := decimal.NewFromInt(500000000000000)
	if token {
		atCap := r.NetAtoms.Shift(-6).Mul(r.UsdPerCoin).Add(r.FeeAtoms.Shift(-18).Mul(wd.GasRate(r)))
		if !r.NetAtoms.IsPositive() || r.TotalUsd.LessThan(atCap) || r.TotalUsd.Sub(atCap).GreaterThanOrEqual(r.UsdPerCoin.Shift(-6)) {
			t.Fatal("unauthorized token amount")
		}
	}
	if (!token && !r.NetAtoms.Add(r.FeeAtoms).Equal(gross)) || r.TotalUsd.StringFixed(2) != total {
		t.Fatal("differs from authorized test spend")
	}
	if r.Status == wd.Ready {
		raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_BASE_WITHDRAWAL_KEY_FILE"))
		if err != nil {
			t.Fatal(err)
		}
		defer clear(raw)
		var h string
		if json.Unmarshal(raw, &h) != nil {
			t.Fatal("invalid test signer file")
		}
		key, err := crypto.HexToECDSA(strings.TrimPrefix(h, "0x"))
		if err != nil {
			t.Fatal("invalid test signer")
		}
		defer key.D.SetInt64(0)
		r, err = s.AuthorizeBase(ctx, id, asset, baseWithdrawalWallet, total, key, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("order=%d status=%s hash=%s netAtoms=%s budgetWei=%s", r.Id, r.Status, r.TxSignature, r.NetAtoms, r.FeeAtoms)
	if r.Status != wd.Executing && r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	recovery, err := chainsend.NewBaseRecovery(db.DB, chain, rc, chainsend.BaseRecoveryConfig{Sender: baseWithdrawalTreasury, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: 10 * time.Second, OperationTimeout: 30 * time.Second, LeaseDuration: 45 * time.Second, MaxAttempts: 140}})
	if err != nil {
		t.Fatal(err)
	}
	recovery.WithWithdrawalSettlement(s.SettleBase)
	for r.Status == wd.Executing {
		_, e := recovery.RunOne(ctx)
		if e != nil && !errors.Is(e, chainreceipt.ErrUnconfirmed) && !errors.Is(e, chainsend.ErrOutcomeUnknown) {
			t.Fatal(e)
		}
		r, err = s.Detail(ctx, 1, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == wd.Executing {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Second):
			}
		}
	}
	if r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	p, err := out.Step(ctx, chainsend.BaseWithdrawalKey(id))
	if err != nil || p.Attempts != 1 {
		t.Fatal("replay", p, err)
	}
	record := rc.RecordNativePayout
	if token {
		record = rc.RecordUSDCPayout
	}
	stored, err := record(ctx, r.TxSignature, r.Sender, r.Recipient, r.NetAtoms.String())
	if err != nil || !stored.Reused {
		t.Fatal("receipt", err)
	}
	if err = s.SettleBase(ctx, p, stored, nil); err != nil {
		t.Fatal(err)
	}
	actual := stored.Receipt.Transaction
	cost, err := decimal.NewFromString(actual.FeeAtoms)
	if err != nil || !r.ActualFeeAtoms.Decimal.Equal(cost) {
		t.Fatal("fee mismatch", err)
	}
	debit := r.NetAtoms.Add(decimal.Min(cost, r.FeeAtoms)).Shift(-18).Mul(r.UsdPerCoin).Truncate(2)
	if token {
		if !p.TransferLogIndex.Valid || p.TransferLogIndex.Int64 != int64(stored.Receipt.Event.Instruction) {
			t.Fatal("missing Transfer log")
		}
		debit = r.NetAtoms.Shift(-6).Mul(r.UsdPerCoin).Add(decimal.Min(cost, r.FeeAtoms).Shift(-18).Mul(r.GasUsdPerCoin.Decimal)).Truncate(2)
	}
	var available, held decimal.Decimal
	if err = db.DB.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil {
		t.Fatal(err)
	}
	var vouchers int
	if err = db.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); err != nil {
		t.Fatal(err)
	}
	if !held.IsZero() || !available.Equal(decimal.NewFromInt(5).Sub(debit)) || vouchers != 1 {
		t.Fatal(available, held, vouchers)
	}
	t.Logf("finalized block=%d hash=%s L2=%s L1=%s operator=%s actualWei=%s chargedUSD=%s returnedUSD=%s heldUSD=%s broadcasts=%d consumeVouchers=%d", actual.Slot, r.TxSignature, actual.ExecutionFeeAtoms, actual.L1FeeAtoms, actual.OperatorFeeAtoms, cost, debit, r.TotalUsd.Sub(debit), held, p.Attempts, vouchers)
}
