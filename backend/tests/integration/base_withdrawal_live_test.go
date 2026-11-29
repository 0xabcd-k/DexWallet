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
	state := os.Getenv("DEXWALLET_TEST_BASE_WITHDRAWAL_STATE")
	if state == "" {
		t.Skip("explicit Base Sepolia isolated round trip")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 27*time.Minute)
	defer cancel()
	db, err := sendprobe.OpenSendDatabase(state, "wd_base_eth", true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://sepolia.base.org"}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "base-withdrawal-live", AsOf: now - 10, ValidUntil: now + 900, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.BaseSepoliaETH, USDPerCoin: "10000", EstimatedGas: "0"}}}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	cfg := &wd.Config{EnableBaseETH: true, BaseETHPreviewTreasury: baseWithdrawalTreasury, MinUSD: "5", MaxUSD: "5", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	s, tx := fundedWithdrawalService(t, db.DB, chain, cfg)
	id := originalWithdrawal(t, db.DB, s, chainassets.BaseSepoliaETH, baseWithdrawalWallet, wd.BaseETHFeeRule)
	conn := sqlx.NewSqlConnFromDB(db.DB)
	rc := chainreceipt.NewBase(conn, tx, chain)
	out, err := chainsend.NewBase(conn, baseWithdrawalTreasury, chain, rc)
	if err != nil {
		t.Fatal(err)
	}
	out.WithWithdrawalSettlement(s.SettleBaseETH)
	r, err := s.Detail(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	gross := decimal.NewFromInt(500000000000000)
	if !r.NetAtoms.Add(r.FeeAtoms).Equal(gross) || !r.TotalUsd.Equal(decimal.NewFromInt(5)) {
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
		r, err = s.AuthorizeBaseETH(ctx, id, baseWithdrawalWallet, "5.00", key, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("order=%d status=%s hash=%s netWei=%s budgetWei=%s", r.Id, r.Status, r.TxSignature, r.NetAtoms, r.FeeAtoms)
	if r.Status != wd.Executing && r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	recovery, err := chainsend.NewBaseRecovery(db.DB, chain, rc, chainsend.BaseRecoveryConfig{Sender: baseWithdrawalTreasury, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: 10 * time.Second, OperationTimeout: 30 * time.Second, LeaseDuration: 45 * time.Second, MaxAttempts: 140}})
	if err != nil {
		t.Fatal(err)
	}
	recovery.WithWithdrawalSettlement(s.SettleBaseETH)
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
	stored, err := rc.RecordNativePayout(ctx, r.TxSignature, r.Sender, r.Recipient, r.NetAtoms.String())
	if err != nil || !stored.Reused {
		t.Fatal("receipt", err)
	}
	if err = s.SettleBaseETH(ctx, p, stored, nil); err != nil {
		t.Fatal(err)
	}
	actual := stored.Receipt.Transaction
	cost, err := decimal.NewFromString(actual.FeeAtoms)
	if err != nil || !r.ActualFeeAtoms.Decimal.Equal(cost) {
		t.Fatal("fee mismatch", err)
	}
	debit := r.NetAtoms.Add(decimal.Min(cost, r.FeeAtoms)).Shift(-18).Mul(r.UsdPerCoin).Truncate(2)
	var available, held decimal.Decimal
	if err = db.DB.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil {
		t.Fatal(err)
	}
	var vouchers int
	if err = db.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); err != nil {
		t.Fatal(err)
	}
	if !held.IsZero() || !available.Equal(r.TotalUsd.Sub(debit)) || vouchers != 1 {
		t.Fatal(available, held, vouchers)
	}
	t.Logf("finalized block=%d hash=%s L2=%s L1=%s operator=%s actualWei=%s chargedUSD=%s returnedUSD=%s heldUSD=%s broadcasts=%d consumeVouchers=%d", actual.Slot, r.TxSignature, actual.ExecutionFeeAtoms, actual.L1FeeAtoms, actual.OperatorFeeAtoms, cost, debit, available, held, p.Attempts, vouchers)
}
