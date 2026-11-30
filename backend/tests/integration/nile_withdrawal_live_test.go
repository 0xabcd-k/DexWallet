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
	state := os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_STATE")
	if state == "" {
		t.Skip("explicit Nile testnet withdrawal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := sendprobe.OpenSendDatabase(state, "wd_nile_trx", true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: "https://nile.trongrid.io"}}, DepositQuotes: &chainassets.DepositQuoteConfig{Version: "nile-withdrawal-live", AsOf: now - 5, ValidUntil: now + 600, Assets: []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	const total = "0.30"
	s, tx := fundedWithdrawalService(t, db.DB, chain, &wd.Config{EnableNileTRX: true, NileTRXPreviewTreasury: nileWithdrawalSender, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}})
	id := originalWithdrawalAmount(t, db.DB, s, chainassets.TRONNileTRX, nileWithdrawalRecipient, wd.NileTRXFeeRule, total)
	conn := sqlx.NewSqlConnFromDB(db.DB)
	rc := chainreceipt.NewTRON(conn, tx, chain)
	out, err := chainsend.NewTRON(conn, nileWithdrawalSender, chain, rc)
	if err != nil {
		t.Fatal(err)
	}
	out.WithWithdrawalSettlement(s.SettleNileTRX)
	r, err := s.Detail(ctx, 1, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.Sender != nileWithdrawalSender || r.TotalUsd.StringFixed(2) != total || !r.UsdPerCoin.Equal(decimal.RequireFromString("0.30")) || r.NetAtoms.Add(r.FeeAtoms).GreaterThan(decimal.NewFromInt(1_000_000)) {
		t.Fatal("unexpected original test terms")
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
		r, err = s.AuthorizeNileTRX(ctx, id, nileWithdrawalRecipient, total, key, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.Status != wd.Executing && r.Status != wd.Completed {
		t.Fatal(r.Status)
	}
	t.Logf("order=%d status=%s txID=%s netSun=%s budgetSun=%s estimatedSun=%s", id, r.Status, r.TxSignature, r.NetAtoms, r.FeeAtoms, r.EstimatedFeeAtoms.Decimal)
	if os.Getenv("DEXWALLET_TEST_NILE_WITHDRAWAL_SIGN_ONLY") == "1" {
		return
	}
	recovery, err := chainsend.NewTRONRecovery(db.DB, chain, rc, chainsend.TRONRecoveryConfig{Sender: nileWithdrawalSender, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: 3 * time.Second, OperationTimeout: 25 * time.Second, LeaseDuration: 35 * time.Second, MaxAttempts: 60}})
	if err != nil {
		t.Fatal(err)
	}
	recovery.WithWithdrawalSettlement(s.SettleNileTRX)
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
	stored, err := rc.RecordNileWithdrawal(ctx, p.TxId, r.Sender, r.Recipient, p.Sun, p.Signature)
	if err != nil || !stored.Reused {
		t.Fatal("receipt reuse", err)
	}
	if err = s.SettleNileTRX(ctx, p, stored, nil); err != nil {
		t.Fatal(err)
	}
	cost, err := decimal.NewFromString(stored.Receipt.Transaction.FeeAtoms)
	if err != nil || !r.ActualFeeAtoms.Valid || !cost.Equal(r.ActualFeeAtoms.Decimal) {
		t.Fatal("fee differs")
	}
	debit := r.NetAtoms.Add(decimal.Min(cost, r.FeeAtoms)).Shift(-6).Mul(r.UsdPerCoin).Truncate(2)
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
		b, err := json.MarshalIndent(map[string]any{"intent": p, "receipt": stored.Receipt, "evidence": raw, "totalUSD": total, "usdPerTRX": r.UsdPerCoin, "budgetSun": r.FeeAtoms, "estimatedSun": r.EstimatedFeeAtoms.Decimal}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(b, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
