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

const nileWithdrawalSender = "TPDBmTxJWYucGk5VjDsSi6jBdvVjpCnCsH"
const nileWithdrawalRecipient = "TDHZum2JgP2ZgfnveW9f3VM3UjaafdJXio"

// The same state file resumes precisely one USD order in a registered test database.
// A separate invocation with no key observes and settles the original signature.
func TestNileTRXWithdrawalRoundTrip(t *testing.T) {
	checkNileWithdrawalRoundTrip(t, false)
}
func TestNileUSDTWithdrawalRoundTrip(t *testing.T) { checkNileWithdrawalRoundTrip(t, true) }

func checkNileWithdrawalRoundTrip(t *testing.T, token bool) {
	t.Helper()
	stateVar, label, total, asset, rule := "DEXWALLET_TEST_NILE_WITHDRAWAL_STATE", "wd_nile_trx", "0.30", chainassets.TRONNileTRX, wd.NileTRXFeeRule
	contract := ""
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}
	if token {
		stateVar, label, total, asset, rule = "DEXWALLET_TEST_NILE_USDT_WITHDRAWAL_STATE", "wd_nile_usdt", "1.01", chainassets.NileWithdrawalUSDT, wd.NileUSDTFeeRule
		contract = chainassets.NileDepositUSDTContract
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "0.98", EstimatedGas: "0"})
	}
	state := os.Getenv(stateVar)
	if state == "" {
		t.Skip("explicit Nile testnet withdrawal")
	}
	recipient := nileWithdrawalRecipient
	first := os.Getenv(strings.TrimSuffix(stateVar, "_STATE") + "_FIRST_RECEIPT_RECIPIENT")
	if first != "" {
		recipient = first
		if !token {
			total = "0.60"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := sendprobe.OpenSendDatabase(state, label, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: "https://nile.trongrid.io", TestUSDTContract: contract}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "nile-withdrawal-live", AsOf: now - 5, ValidUntil: now + 600, Assets: rates}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	cfg := &wd.Config{EnableNileTRX: !token, NileTRXPreviewTreasury: nileWithdrawalSender, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	if token {
		cfg.NileUSDTEnergyLimitSun = 3000000
	}
	s, tx := fundedWithdrawalService(t, db.DB, chain, cfg)
	id := originalWithdrawalAmount(t, db.DB, s, asset, recipient, rule, total)
	conn := sqlx.NewSqlConnFromDB(db.DB)
	rc := chainreceipt.NewTRON(conn, tx, chain)
	out, err := chainsend.NewTRON(conn, nileWithdrawalSender, chain, rc)
	if err != nil {
		t.Fatal(err)
	}
	out.WithWithdrawalSettlement(s.SettleNile)
	r, err := s.Detail(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	if token && (r.NetAtoms.String() != "6632" || r.FeeAtoms.String() != "3345000" || r.EnergyLimitSun.Int64 != 3000000 || !r.UsdPerCoin.Equal(decimal.RequireFromString("0.98")) || !wd.GasRate(r).Equal(decimal.RequireFromString("0.30"))) {
		t.Fatal("unexpected original token terms")
	}
	if r.Sender != nileWithdrawalSender || r.TotalUsd.StringFixed(2) != total || (!token && (!r.UsdPerCoin.Equal(decimal.RequireFromString("0.30")) || r.NetAtoms.Add(r.FeeAtoms).Shift(-6).Mul(r.UsdPerCoin).GreaterThan(r.TotalUsd))) {
		t.Fatal("unexpected original test terms")
	}
	if !token && first != "" && !r.FirstReceiptFeeAtoms.IsPositive() {
		t.Fatal("missing activation estimate")
	}
	if r.Status == wd.Ready {
		raw, e := os.ReadFile(os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_KEY_FILE"))
		if e != nil {
			t.Fatal(e)
		}
		defer clear(raw)
		var secret string
		if json.Unmarshal(raw, &secret) != nil {
			t.Fatal("expected a test signing key file")
		}
		key, e := crypto.HexToECDSA(strings.TrimPrefix(secret, "0x"))
		if e != nil {
			t.Fatal("invalid test signing key")
		}
		defer key.D.SetInt64(0)
		r, err = s.AuthorizeNile(ctx, id, asset, recipient, total, key, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.Status != wd.Executing && r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	t.Logf("order=%d status=%s txID=%s netAtoms=%s budgetSun=%s estimatedSun=%s", id, r.Status, r.TxSignature, r.NetAtoms, r.FeeAtoms, r.EstimatedFeeAtoms.Decimal)
	if os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_SIGN_ONLY") == "1" {
		return
	}
	recovery, err := chainsend.NewTRONRecovery(db.DB, chain, rc, chainsend.TRONRecoveryConfig{Sender: nileWithdrawalSender, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: 3 * time.Second, OperationTimeout: 25 * time.Second, LeaseDuration: 35 * time.Second, MaxAttempts: 60}})
	if err != nil {
		t.Fatal(err)
	}
	recovery.WithWithdrawalSettlement(s.SettleNile)
	if note := os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_RETRY_NOTE"); note != "" && r.Status == wd.Executing {
		if err := recovery.Retry(ctx, chainsend.TRONWithdrawalKey(id), "testnet operator", note); err != nil {
			t.Fatal(err)
		}
	}
	for r.Status == wd.Executing {
		_, err = recovery.RunOne(ctx)
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal(err)
		}
		r, err = s.Detail(ctx, 1, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == wd.Executing {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(3 * time.Second):
			}
		}
	}
	if r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	p, err := out.Step(ctx, chainsend.TRONWithdrawalKey(id))
	if err != nil || p.Attempts != 1 {
		t.Fatal("replay", err)
	}
	var stored chainreceipt.Stored
	if token {
		stored, err = rc.RecordNileUSDTWithdrawal(ctx, p.TxId, r.Sender, r.Recipient, p.TokenContract, p.TokenAtoms, p.Signature, p.FeeLimitSun)
		if err == nil && (!p.TransferLogIndex.Valid || int(p.TransferLogIndex.Int64) != stored.Receipt.Event.Instruction || stored.Receipt.Event.Atoms != r.NetAtoms.String()) {
			t.Fatal("wrong original transfer event")
		}
	} else {
		stored, err = rc.RecordNileWithdrawal(ctx, p.TxId, r.Sender, r.Recipient, p.Sun, p.Signature, r.ActivationFeeSun)
	}
	if err != nil || !stored.Reused {
		t.Fatal("receipt reuse", err)
	}
	if err = s.SettleNile(ctx, p, stored, nil); err != nil {
		t.Fatal(err)
	}
	cost, err := decimal.NewFromString(stored.Receipt.Transaction.FeeAtoms)
	if err != nil || !r.ActualFeeAtoms.Valid || !cost.Equal(r.ActualFeeAtoms.Decimal) {
		t.Fatal("fee differs")
	}
	debit := r.NetAtoms.Shift(-6).Mul(r.UsdPerCoin).Add(decimal.Min(cost, r.FeeAtoms).Shift(-6).Mul(wd.GasRate(r))).Truncate(2)
	var available, held decimal.Decimal
	var vouchers int
	if err = db.DB.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held); err != nil {
		t.Fatal(err)
	}
	if err = db.DB.QueryRow("SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal' AND business_id=? AND action='consume'", id).Scan(&vouchers); err != nil {
		t.Fatal(err)
	}
	if vouchers != 1 || !held.IsZero() || !available.Equal(decimal.NewFromInt(5).Sub(debit)) {
		t.Fatal("ledger mismatch", available, held, vouchers)
	}
	t.Logf("solid block=%d feeSun=%s chargedUSD=%s returnedUSD=%s heldUSD=%s broadcasts=%d consumeVouchers=%d", stored.Receipt.Transaction.Slot, cost, debit, r.TotalUsd.Sub(debit), held, p.Attempts, vouchers)
	if path := os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_EVIDENCE"); path != "" {
		var raw json.RawMessage
		if err = db.DB.QueryRow("SELECT evidence_json FROM chain_observed_transaction WHERE network=? AND signature=?", chainassets.TRONNile, p.TxId).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		b, err := json.MarshalIndent(map[string]any{"intent": p, "receipt": stored.Receipt, "evidence": raw, "totalUSD": total, "usdPerTRX": wd.GasRate(r), "usdPerCoin": r.UsdPerCoin, "budgetSun": r.FeeAtoms, "estimatedSun": r.EstimatedFeeAtoms.Decimal}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(b, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
