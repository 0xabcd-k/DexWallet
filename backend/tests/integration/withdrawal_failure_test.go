//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestSolWithdrawalFailedSettlement(t *testing.T) {
	const dest = "8TvEi1cXCtMdkYdTruvxUNQNqBXyCkeiUMcFBUZYbH9r"
	const originalSig = "4XiXjhvMfwj9v1TLZaheorDWX35DN12mhFYoa6sGKom2t9ptgkzw1ioQ2K5ayzFqsM9s3GfLZxyDZHGjFs4R2eWy"
	block := chainassets.SolanaBlock{Blockhash: "EounZ2RdTEvY6H4nmKW9XNyAwDUfnTHnPfmfTT66q2VZ", LastValidBlockHeight: 500000000}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/sol-failed-native.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured chainassets.SolanaEvidence
	if err = json.Unmarshal(raw, &captured); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, rate, cap, decision, charge string
		legacy, public                    bool
	}{
		{"actual", "4000", "5000", wd.OrdinaryFailure, "0.02", false, false},
		{"cap", "4000", "2500", wd.OrdinaryFailure, "0.01", false, false},
		{"platform", "4000", "5000", wd.PlatformFault, "0.00", false, false},
		{"old_order", "4000", "5000", "", "0.00", true, false},
		{"public_receipt", "100", "5000", "", "0.00", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, _ := userDatabase(t, "wd_fail_"+tc.name)
			conn := sqlx.NewSqlConnFromDB(db)
			pub, key, e := ed25519.GenerateKey(nil)
			if e != nil {
				t.Fatal(e)
			}
			sender := base58.Encode(pub)
			rate, cap := decimal.RequireFromString(tc.rate), decimal.RequireFromString(tc.cap)
			net := decimal.NewFromInt(5).Shift(9).Div(rate).Floor().Sub(cap)
			if tc.public {
				sender = wdTreasury
				net = decimal.NewFromInt(1)
			} // replay the exact published chain message
			q := &executionQuote{chainassets.WithdrawalTerms{Rate: rate, NetAtoms: net, FeeAtoms: cap, RateSource: "test_sheet", RateVersion: "failure-fixture", ExpiresAt: time.Now().Add(time.Minute), Block: block}}
			s, tx := withdrawalFixture(t, db, q, sender)
			a := user.Actor{UserID: 1, AuthVersion: 1}
			r, e := s.Quote(ctx, a, dest, "5")
			if e != nil {
				t.Fatal(e)
			}
			consent := wd.FailedFeeRule
			if tc.legacy {
				mustExec(t, db, "UPDATE usd_withdrawal SET failure_fee_rule='' WHERE id=?", r.Id)
				consent = ""
			} else if _, e = s.Confirm(ctx, a, r.Id, ""); e == nil {
				t.Fatal("missing consent accepted")
			}
			r, e = s.Confirm(ctx, a, r.Id, consent)
			if e != nil {
				t.Fatal(e)
			}
			_, src := receiptFixtureSource(t, "sol")
			receipts := chainreceipt.New(conn, tx, src)
			node := &payoutRPC{block: block, height: block.LastValidBlockHeight, submit: func([]byte) error { t.Fatal("rebroadcast a known failure"); return nil }}
			engine, e := chainsend.NewSolana(conn, sender, node, receipts)
			if e != nil {
				t.Fatal(e)
			}
			engine.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
			src.proof = captured
			if tc.public {
				// This probe deliberately attempted a 1-lamport transfer. Its detached public
				// signature exercises the exact receipt without needing keys or another send.
				e = tx.TransactCtx(ctx, func(ctx context.Context, st sqlx.Session) error {
					id, e := engine.InsertSignedWithdrawal(ctx, st, r.Id, chainassets.SolanaDevnetSOL, sender, dest, "1", block, originalSig, false)
					if e != nil {
						return e
					}
					_, e = st.ExecCtx(ctx, "UPDATE usd_withdrawal SET status=?,solana_payout_id=?,tx_signature=? WHERE id=?", wd.Executing, id, originalSig, r.Id)
					return e
				})
				if e != nil {
					t.Fatal(e)
				}
			} else {
				r, e = s.AuthorizeSolana(ctx, r.Id, dest, "5.00", key, engine)
				if e != nil {
					t.Fatal(e)
				}
				proof := strings.NewReplacer(wdTreasury, sender, originalSig, r.TxSignature, `"lamports": 1`, `"lamports": `+net.String()).Replace(string(captured.Transaction))
				src.proof.Transaction = json.RawMessage(proof)
			}
			orderID := r.Id
			request := chainsend.SolanaWithdrawalKey(orderID)
			originalProof := src.proof
			src.proof.Transaction = json.RawMessage("null")
			if _, e = engine.Step(ctx, request); !errors.Is(e, chainreceipt.ErrUnconfirmed) {
				t.Fatal("status alone", e)
			}
			funds := func(available, held string) {
				t.Helper()
				var x, y decimal.Decimal
				if e := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&x, &y); e != nil || x.StringFixed(2) != available || y.StringFixed(2) != held {
					t.Fatal(x, y, e)
				}
			}
			funds("0.00", "5.00")
			src.proof = originalProof
			if tc.name == "actual" {
				mustExec(t, db, "ALTER TABLE solana_payout ADD CONSTRAINT wd_abort CHECK (state <> 'failed')")
				if _, e = engine.Step(ctx, request); e == nil {
					t.Fatal("expected transaction rollback")
				}
				funds("0.00", "5.00")
				mustExec(t, db, "ALTER TABLE solana_payout DROP CHECK wd_abort")
			}
			run := func() error {
				p, e := engine.Step(ctx, request)
				if e == nil && p.State != chainsend.SolanaFailed {
					t.Errorf("unexpected payout %s", p.State)
				}
				return e
			}
			if tc.public {
				recovery, e := chainsend.NewSolanaRecovery(db, node, receipts, chainsend.SolanaRecoveryConfig{Sender: sender, RecoveryPolicy: chainsend.RecoveryPolicy{Workers: 1, PollInterval: time.Second, RetryInterval: time.Second, OperationTimeout: 10 * time.Second, LeaseDuration: 20 * time.Second, MaxAttempts: 5}})
				if e != nil {
					t.Fatal(e)
				}
				recovery.WithWithdrawalSettlement(s.SettleSolana, s.FailSolana)
				work, e := recovery.RunOne(ctx)
				if !work || e != nil {
					t.Fatal("failed receipt recovery", work, e)
				}
				work, e = recovery.RunOne(ctx)
				if work || e != nil {
					t.Fatal("terminal failure reclaimed", work, e)
				}
				if e = recovery.Retry(ctx, request, "operator", "check original"); !errors.Is(e, chainsend.ErrRecoveryRetryDenied) {
					t.Fatal("reopened failed payout", e)
				}
				rows, e := recovery.List(ctx, chainsend.RecoveryFailed, 10)
				if e != nil || len(rows) != 1 || rows[0].Signature != originalSig {
					t.Fatal(rows, e)
				}
			}
			results := make(chan error, 2)
			for range 2 {
				go func() { results <- run() }()
			}
			for range 2 {
				if e = <-results; e != nil {
					t.Fatal(e)
				}
			}
			r, e = s.Detail(ctx, 1, orderID)
			if e != nil || !r.FailureFeeAtoms.Decimal.Equal(decimal.NewFromInt(5000)) || r.FailureSlot.Int64 != 527602972 || !json.Valid([]byte(r.FailureEvidence.String)) {
				t.Fatal("missing verified fee", e)
			}
			if tc.decision != "" {
				held := wd.FailureBillableUSD(r)
				if r.Status != wd.FailureReview || !r.FailureFeeHoldId.Valid {
					t.Fatal("unreserved cost")
				}
				funds(r.TotalUsd.Sub(held).StringFixed(2), held.StringFixed(2))
				mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'failure@example.test','unused')")
				review := func(d string) (bool, error) {
					var changed bool
					err := tx.TransactCtx(ctx, func(ctx context.Context, st sqlx.Session) error {
						_, v, e := s.ReviewInSession(ctx, st, orderID, 1, d, "reviewed finalized evidence")
						changed = v
						return e
					})
					return changed, err
				}
				for i := range 2 {
					changed, e := review(tc.decision)
					if e != nil || changed != (i == 0) {
						t.Fatal(changed, e)
					}
				}
				opposite := wd.OrdinaryFailure
				if tc.decision == opposite {
					opposite = wd.PlatformFault
				}
				if _, e = review(opposite); e == nil {
					t.Fatal("overrode original decision")
				}
			}
			funds(decimal.NewFromInt(5).Sub(decimal.RequireFromString(tc.charge)).StringFixed(2), "0.00")
			if _, e = s.Cancel(ctx, a, orderID); e == nil {
				t.Fatal("cancelled final payout")
			}
			src.proof = chainassets.SolanaEvidence{}
			if e = run(); e != nil {
				t.Fatal("restart required a new receipt", e)
			}
			var events, holds, consume int
			if e = db.QueryRow("SELECT (SELECT COUNT(*) FROM chain_transfer_event),(SELECT COUNT(*) FROM account_hold WHERE status='held'),(SELECT COUNT(*) FROM ledger_voucher WHERE business_type='withdrawal_fee' AND action='consume')").Scan(&events, &holds, &consume); e != nil || events != 0 || holds != 0 || (consume == 1) != (tc.charge != "0.00") || consume > 1 {
				t.Fatal(events, holds, consume, e)
			}
		})
	}
}
