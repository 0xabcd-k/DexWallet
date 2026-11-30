//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonFailedQuote struct{ tonHoldQuoter }

func (tonFailedQuote) PreviewTONWithdrawal(_ context.Context, _ int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, _ decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	return chainassets.TONWithdrawalPreview{Sender: cfg.Treasury, Recipient: recipient, RecipientState: "active", Sent: decimal.New(5, -2), FeeBudget: decimal.New(1, -3), USDPerTON: decimal.NewFromInt(50), PlatformFee: decimal.New(387735, -9), RateSource: "test_sheet", RateVersion: "failure-test", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func TestTONWithdrawalFailedSettlement(t *testing.T) {
	for _, tc := range []struct{ name, review, finalBalance string }{{"shortfall", "", "5.00"}, {"ordinary", wd.OrdinaryFailure, "4.99"}, {"platform", wd.PlatformFault, "5.00"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f := recoverySample(t, "ton-withdrawal-skipped")
			db, _ := userDatabase(t, "ton_failed_"+tc.name)
			cfg := &wd.Config{EnableTON: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: f.Intent.Sender, TonAPIURL: "https://testnet.tonapi.io", FeeBudgetNano: 1000000}, MinUSD: "2.55", MaxUSD: "2.55", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
			s, tx := fundedWithdrawalService(t, db, tonFailedQuote{}, cfg)
			id := originalWithdrawalAmount(t, db, s, chainassets.TONTestnetNative, f.Intent.Recipient, wd.TONNativeFeeRule, "2.55")
			key := chainsend.TONWithdrawalKey(id)
			f.Intent.Key = key
			restoreRecoveryFixture(t, db, f)
			mustExec(t, db, "UPDATE usd_withdrawal SET status='executing',ton_intent_id=(SELECT id FROM chain_send_intent WHERE request_key=?),tx_signature=? WHERE id=?", key, f.Intent.BodyHash, id)
			if tc.review != "" {
				// Synthetic variant: preserve the verified fee delta while removing the proven treasury shortfall.
				var page struct {
					Transactions []map[string]any `json:"transactions"`
				}
				if err := json.Unmarshal(f.Evidence.Parent, &page); err != nil {
					t.Fatal(err)
				}
				parent := page.Transactions[0]
				parent["account_state_before"].(map[string]any)["balance"] = "100000000"
				parent["account_state_after"].(map[string]any)["balance"] = "99678347"
				f.Evidence.Parent, _ = json.Marshal(page)
			}
			conn := sqlx.NewSqlConnFromDB(db)
			var src chainreceipt.TONSource = recoveryFixtureSource(t, f)
			if tc.review == "" && os.Getenv("DEXWALLET_TEST_TON_FAILED_RECEIPT") == "1" {
				node, e := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com", APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, nil)
				if e != nil {
					t.Fatal(e)
				}
				defer node.Close()
				src = node
			}
			receipts := chainreceipt.NewTON(conn, tx, src)
			out := tonSender(t, db, tx, f.Wallet, nil, tonSendBroadcast(tonNoBroadcast))
			out.WithWithdrawalSettlement(s.SettleTON, s.FailTON)
			recovery, err := chainsend.NewRecovery(db, out, receipts, recoveryConfig(f.Wallet))
			if err != nil {
				t.Fatal(err)
			}
			funds := func(avail, held string) {
				t.Helper()
				var a, h decimal.Decimal
				if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); err != nil || a.StringFixed(2) != avail || h.StringFixed(2) != held {
					t.Fatal(a, h, err)
				}
			}
			funds("2.45", "2.55")
			if tc.review == wd.OrdinaryFailure {
				fake := src.(*recoverySource)
				original := fake.proof.Parent
				fake.proof.Parent = bytes.Replace(original, []byte(`"finality":"finalized"`), []byte(`"finality":"pending"`), 1)
				if _, e := out.Step(ctx, key, receipts); !errors.Is(e, chainreceipt.ErrTONWithdrawalObserved) {
					t.Fatal("unfinalized sender observation", e)
				}
				funds("2.45", "2.55")
				fake.proof.Parent = original
				mustExec(t, db, "ALTER TABLE chain_send_intent ADD CONSTRAINT force_settle_rollback CHECK (recovery_state<>'failed')")
				if _, e := out.Step(ctx, key, receipts); e == nil || errors.Is(e, chainsend.ErrTONWithdrawalFailed) {
					t.Fatal("expected rollback", e)
				}
				funds("2.45", "2.55")
				mustExec(t, db, "ALTER TABLE chain_send_intent DROP CHECK force_settle_rollback")
			}
			if worked, e := recovery.RunOne(ctx); e != nil || !worked {
				t.Fatal(worked, e)
			}
			for range 2 {
				if _, e := out.Step(ctx, key, receipts); !errors.Is(e, chainsend.ErrTONWithdrawalFailed) {
					t.Fatal("completed failure lost on replay", e)
				}
			}
			if e := recovery.Retry(ctx, key, "test", "retry"); !errors.Is(e, chainsend.ErrRecoveryRetryDenied) {
				t.Fatal("reopened failed transaction", e)
			}
			rows, e := recovery.List(ctx, chainsend.RecoveryFailed, 10)
			r, err := s.Detail(ctx, 1, id)
			if err != nil || e != nil || len(rows) != 1 || rows[0].ReceiptHash != r.TonReceiptHash || r.FailureFeeAtoms.Decimal.String() != "321602" || !r.TonFailureStorageNano.Valid || r.TonFailureStorageNano.Decimal.String() != "51" || r.FailureSlot.Int64 != 101300805 || !json.Valid([]byte(r.FailureEvidence.String)) {
				t.Fatal("failure evidence", err, e)
			}
			if tc.review != "" {
				if r.Status != wd.FailureReview || !r.FailureFeeHoldId.Valid {
					t.Fatal(r.Status)
				}
				funds("4.99", "0.01")
				mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'ton-review@example.test','unused')")
				for i := range 2 {
					err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						_, changed, e := s.ReviewInSession(ctx, session, id, 1, tc.review, "reviewed failure")
						if e == nil && changed != (i == 0) {
							t.Error("duplicate review")
						}
						return e
					})
					if err != nil {
						t.Fatal(err)
					}
				}
			} else if r.Status != wd.Failed || r.FailureDecision != wd.PlatformFault || r.FailureFeeHoldId.Valid {
				t.Fatal("platform shortfall charged user", r.Status)
			}
			funds(tc.finalBalance, "0.00")
			if tc.review == "" {
				down, err := os.ReadFile("../../manifest/sql/diff/business/000061_ton_withdrawal_failure.down.sql")
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(string(down))
				var guard *mysql.MySQLError
				if !errors.As(err, &guard) || guard.Number != 3819 {
					t.Fatal("failed TON history downgrade guard", err)
				}
			}
			var events int
			if err = db.QueryRow("SELECT COUNT(*) FROM chain_transfer_event").Scan(&events); err != nil || events != 0 {
				t.Fatal("unexpected receipt", events, err)
			}
		})
	}
}
