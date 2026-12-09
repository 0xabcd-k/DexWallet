//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The signatures are from testnet. Skipped dispatch costs and the unused
// checkpoint in failure cases model finalized evidence; no real deposit failed.
func TestTONDepositUSDReserve(t *testing.T) {
	for _, tc := range []struct{ asset, mode string }{
		{"self", "success"}, {"self", "unsent"}, {"self", "unknown"}, {"self", "below_cent"},
		{"self", "ordinary_failure"}, {"other-jetton", "ordinary_failure"}, {"other-jetton", "platform_fault"},
	} {
		t.Run(tc.asset+"/"+tc.mode, func(t *testing.T) {
			raw, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-funded-" + tc.asset + ".json")
			var f tonDepositProof
			if err != nil || json.Unmarshal(raw, &f) != nil {
				t.Fatal("funded order fixture", err)
			}
			q := f.Quote
			userSig, _ := hex.DecodeString(f.UserSignature)
			platformSig, _ := hex.DecodeString(f.PlatformSignature)
			r, err := q.TONRelay(userSig, platformSig)
			if err != nil {
				t.Fatal(err)
			}
			db, users := userDatabase(t, "tgas_"+tc.asset[:1]+"_"+tc.mode)
			ctx := context.Background()
			conn := sqlx.NewSqlConnFromDB(db)
			runner := transaction.New(db)
			ledger := account.New(accounts.NewUserAccountModel(conn))
			orders := deposit.NewTonOrders(conn, deposit.NewConfirmations(conn, nil, ""), users, runner, nil, ledger)
			mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer'),(2,'beneficiary')")
			mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES(1,'usd_balance',1),(2,'usd_balance',5)")
			if err := deposit.OfferTONReserve(ctx, ledger, 1, &q); err != nil || q.FeeFundingPending {
				t.Fatal("offer", err)
			}
			cap := decimal.RequireFromString(q.TONFailureFeeCapUSD)
			snapshot, _ := json.Marshal(q)
			at := time.UnixMilli(q.QuotedAt).UTC()
			mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
			reserve := func() error {
				return runner.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
					var payment sql.NullString
					if r.Jetton != nil {
						payment = sql.NullString{String: chainassets.TONJettonPaymentKey(r.Sender, r.Jetton.PaymentHash), Valid: true}
					}
					res, err := tx.ExecCtx(ctx, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,jetton_payment_key) VALUES(?,?,?,?,?,'signed',?,?,?)", q.QuoteIdx, r.AuthHash, f.UserSignature, f.OrderSignature, at, f.PlatformSignature, r.DispatchHash, payment)
					if err != nil {
						return err
					}
					id, err := res.LastInsertId()
					if err != nil {
						return err
					}
					return deposit.ReserveTONDepositGas(ctx, tx, ledger, 1, id, q)
				})
			}
			mustExec(t, db, "UPDATE user_account SET balance=0 WHERE user_id=1")
			if err = reserve(); !errors.Is(err, account.ErrInsufficientBalance) {
				t.Fatal("funds spent since quote", err)
			}
			var count int
			if err = db.QueryRow("SELECT (SELECT COUNT(*) FROM ton_deposit_order)+(SELECT COUNT(*) FROM account_hold)").Scan(&count); err != nil || count != 0 {
				t.Fatal("partial acceptance", err, count)
			}
			mustExec(t, db, "UPDATE user_account SET balance=1 WHERE user_id=1")
			if err = reserve(); err != nil {
				t.Fatal(err)
			}
			balances := func(payer, held string) {
				t.Helper()
				var a, h, b, bh decimal.Decimal
				if err := db.QueryRow("SELECT p.balance,p.held_balance,b.balance,b.held_balance FROM user_account p JOIN user_account b ON b.user_id=2 WHERE p.user_id=1").Scan(&a, &h, &b, &bh); err != nil ||
					a.StringFixed(2) != payer || h.StringFixed(2) != held || !b.Equal(decimal.NewFromInt(5)) || !bh.IsZero() {
					t.Fatal("balances", err, a, h, b, bh)
				}
			}
			available := decimal.NewFromInt(1).Sub(cap).StringFixed(2)
			balances(available, cap.StringFixed(2))
			history := &tonDepositHistory{hash: r.DispatchHash, evidence: f.Evidence}
			worker := deposit.NewTonExecution(conn, runner, ledger, history)
			step := func() {
				t.Helper()
				if _, err := worker.Step(ctx, q.QuoteIdx, deposit.TonBudget{}, nil); err != nil {
					t.Fatal("recovery", err)
				}
			}
			if tc.mode == "success" {
				step()
				step()
				o, err := orders.Get(ctx, 1, q.QuoteIdx)
				if err != nil || o.State != deposit.TonCredited || o.FailureFeeOutcome != "covered_on_chain" || !o.FailureFeeChargedUsd.Decimal.IsZero() {
					t.Fatal("credit and release", err)
				}
				balances(decimal.NewFromInt(1).Add(o.CreditedUsd.Decimal).StringFixed(2), "0.00")
				return
			}
			if tc.mode == "unknown" || tc.mode == "unsent" {
				history.evidence = chainassets.TONEvidence{Dispatch: json.RawMessage(`{"transactions":[]}`)}
				if tc.mode == "unknown" {
					mustExec(t, db, "UPDATE ton_deposit_order SET fee_broadcast_at=UTC_TIMESTAMP(3)")
				}
				step()
				step()
				o, err := orders.Get(ctx, 1, q.QuoteIdx)
				if err != nil || o.State != deposit.TonReview {
					t.Fatal("expiry", err)
				}
				if tc.mode == "unknown" {
					balances(available, cap.StringFixed(2))
					if o.FailureFeeOutcome != "" {
						t.Fatal("unknown charged")
					}
				} else {
					balances("1.00", "0.00")
					if o.FailureFeeOutcome != "not_executed" {
						t.Fatal("unsent hold")
					}
				}
				return
			}
			fee := int64(400099) // Removing platform storage crosses a cent at 100 USD/TON.
			if tc.mode == "below_cent" {
				fee = 102
			}
			if tc.asset == "other-jetton" && tc.mode == "ordinary_failure" {
				fee = 9000000
			} // Above the cap.
			mustExec(t, db, "UPDATE ton_deposit_order SET state='review',execution_failed=1,actual_fee_nano=?,platform_storage_nano=101,failure_platform_shortfall=0,fee_broadcast_at=UTC_TIMESTAMP(3)", fee)
			history.audit = chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationUnknown}
			step()
			if err := worker.ResolveDepositGas(ctx, q.QuoteIdx, r.DispatchHash, deposit.TonGasOrdinaryFailure, "incomplete audit"); err == nil {
				t.Fatal("charged without proof")
			}
			history.audit.Status = chainassets.TONAuthorizationSeen
			history.audit.Complete = true
			step()
			balances(available, cap.StringFixed(2))
			history.audit = chainassets.TONAuthorizationAudit{AuthHash: r.AuthHash, Status: chainassets.TONAuthorizationUnused, Complete: true, MasterSeqno: 42, ShardRoot: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", ShardTime: q.TON.ValidUntil + 1}
			step()
			step()
			charge := decimal.Zero
			if tc.mode != "below_cent" {
				balances(available, cap.StringFixed(2))
				if err := worker.ResolveDepositGas(ctx, q.QuoteIdx, strings.Repeat("f", 64), tc.mode, "verified cause"); err == nil {
					t.Fatal("unrelated dispatch accepted")
				}
				done := make(chan error, 2)
				for range 2 {
					go func() { done <- worker.ResolveDepositGas(ctx, q.QuoteIdx, r.DispatchHash, tc.mode, "verified cause") }()
				}
				for range 2 {
					if err := <-done; err != nil {
						t.Fatal(err)
					}
				}
				if err := worker.ResolveDepositGas(ctx, q.QuoteIdx, r.DispatchHash, tc.mode, "replaced evidence"); err == nil {
					t.Fatal("replaced decision")
				}
				if tc.mode == deposit.TonGasOrdinaryFailure {
					charge = decimal.Min(cap, decimal.New(fee-101, -9).Mul(decimal.RequireFromString(q.GasUSDPerCoin)).Truncate(2))
				}
			}
			o, err := orders.Get(ctx, 1, q.QuoteIdx)
			if err != nil || o.State != deposit.TonFailed || o.FailureFeeOutcome != tc.mode || !o.FailureFeeChargedUsd.Valid || !charge.Equal(o.FailureFeeChargedUsd.Decimal) || o.CreditVoucherId.Valid {
				t.Fatal("final fee", err, o)
			}
			balances(decimal.NewFromInt(1).Sub(charge).StringFixed(2), "0.00")
		})
	}
}

// A zero-cent grant is still an explicit user decision. It needs no USD
// account balance and must survive deploy/rollback just like a positive grant.
func TestTONZeroCentGrantMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_zero_grant")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, v := range []uint{78, 77, 78} {
		if err = m.Migrate(v); err != nil {
			t.Fatal("empty migration", v, err)
		}
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-funded-self.json")
	var f tonDepositProof
	if err != nil || json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture", err)
	}
	q := f.Quote
	q.USDPerCoin, q.GasUSDPerCoin, q.GasUSD, q.TONFailureFeeCapUSD = "1", "1", q.EstimatedGas, "0.00"
	ctx := context.Background()
	conn := sqlx.NewSqlConnFromDB(db)
	ledger := account.New(accounts.NewUserAccountModel(conn))
	if err = deposit.OfferTONReserve(ctx, ledger, 1, &q); err != nil || q.FeeFundingPending {
		t.Fatal("zero offer", err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	snapshot, _ := json.Marshal(q)
	at := time.UnixMilli(q.QuotedAt).UTC()
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,?,?,?)", q.QuoteIdx, snapshot, time.UnixMilli(q.ExpiresAt).UTC(), at)
	// Seed the order row in the same way as a grant that has just been accepted.
	err = transaction.New(db).TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		res, err := tx.ExecCtx(ctx, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state) VALUES(?,?,?,?,?,'accepted')", q.QuoteIdx, strings.Repeat("a", 64), f.UserSignature, f.OrderSignature, at)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return deposit.ReserveTONDepositGas(ctx, tx, ledger, 1, id, q)
	})
	if err != nil {
		t.Fatal(err)
	}
	var check bool
	if err = db.QueryRow("SELECT failure_fee_cap_usd=0 AND failure_fee_hold_id IS NULL AND (SELECT COUNT(*) FROM account_hold)=0 FROM ton_deposit_order WHERE quote_idx=?", q.QuoteIdx).Scan(&check); err != nil || !check {
		t.Fatal("zero grant", err)
	}
	if err = m.Migrate(77); err == nil || !strings.Contains(err.Error(), "ton_deposit_gas_rollback_guard") {
		t.Fatal("dropped explicit zero-cent grant", err)
	}
}

func TestTONShortfallMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_relay_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(83); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	idx := strings.Repeat("b", 32)
	mustExec(t, db, "INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at) VALUES(?,1,'{}',UTC_TIMESTAMP()+INTERVAL 1 MINUTE,UTC_TIMESTAMP())", idx)
	mustExec(t, db, "INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash,execution_failed,actual_fee_nano,platform_storage_nano) VALUES(?,?,?,?,UTC_TIMESTAMP(),'review',?,?,1,410000,521)", idx, strings.Repeat("a", 64), strings.Repeat("a", 128), strings.Repeat("b", 128), strings.Repeat("c", 128), strings.Repeat("d", 64))
	for _, version := range []uint{84, 83, 84} {
		if err := m.Migrate(version); err != nil {
			t.Fatal(version, err)
		}
	}
	var flag sql.NullInt64
	if err := db.QueryRow("SELECT failure_platform_shortfall FROM ton_deposit_order").Scan(&flag); err != nil || flag.Valid {
		t.Fatal("legacy receipt misclassified", err)
	}
	mustExec(t, db, "UPDATE ton_deposit_order SET failure_platform_shortfall=1")
	if err := m.Migrate(83); err == nil || !strings.Contains(err.Error(), "ck_ton_relay_shortfall_rollback") {
		t.Fatal("downgrade discarded verified receipt", err)
	}
	if err := db.QueryRow("SELECT failure_platform_shortfall FROM ton_deposit_order").Scan(&flag); err != nil || !flag.Valid || flag.Int64 != 1 {
		t.Fatal("lost platform fault", err)
	}
}
