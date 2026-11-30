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
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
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

type jettonFailureQuote struct {
	jettonOrderQuote
	bounced bool
}

func (q jettonFailureQuote) PreviewTONUSDTWithdrawal(ctx context.Context, userID int64, cfg chainassets.TONWithdrawalConfig, recipient, key string, total decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	v, err := q.jettonOrderQuote.PreviewTONUSDTWithdrawal(ctx, userID, cfg, recipient, key, total)
	v.Budget = decimal.New(5, -4)
	v.NetworkFee = decimal.New(37, -5)
	v.USDPerTON = decimal.NewFromInt(100)
	if q.bounced {
		v.NetUSDT = decimal.New(81001, -6)
		v.Budget = decimal.New(589990, -9)
	}
	return v, err
}

func (s *recoverySource) ReadTONJettonWithdrawalEvidence(ctx context.Context, _, _ string) (chainassets.TONEvidence, error) {
	return s.ReadTONSendEvidence(ctx, "", "")
}

func TestJettonWithdrawalFailedSettlement(t *testing.T) {
	for _, scenario := range []string{"shortfall", "ordinary", "platform", "legacy", "bounce"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			sample, total, available := "ton-jetton-withdrawal-skipped", "0.07", "4.93"
			receipt, fee, storage := "eb897c7889e94884492c2f3ca2df428128c255dbb128492da680a7263bed24d8", "374201", "14"
			bounced := scenario == "bounce"
			if bounced {
				sample, total, available = "ton-jetton-withdrawal-bounce", "0.14", "4.86"
				receipt, fee, storage = "edb96a132e2c18bd80fea3ac4abee882af805e1534bf1e25f92eedc31a3e1f42", "748404", "167"
			}
			f := recoverySample(t, sample)
			db, _ := userDatabase(t, "jetton_failed_"+scenario)
			cfg := &wd.Config{EnableTONUSDT: true, TONPreview: &chainassets.TONWithdrawalConfig{Treasury: f.Intent.Sender, TonAPIURL: "https://testnet.tonapi.io", JettonFeeBudgetNano: 500000}, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
			s, tx := fundedWithdrawalService(t, db, jettonFailureQuote{bounced: bounced}, cfg)
			actor := user.Actor{UserID: 1, AuthVersion: 1}
			row, err := s.QuoteAsset(ctx, actor, chainassets.TONDepositTestUSDT, f.Intent.Recipient, total)
			if err != nil {
				t.Fatal(err)
			}
			consent := wd.TONUSDTFailureRule
			if scenario == "legacy" {
				// An existing business 63 quote carries only success and storage authorization.
				mustExec(t, db, "UPDATE usd_withdrawal SET failure_fee_rule='' WHERE id=?", row.Id)
				consent = ""
			}
			if _, err = s.ConfirmOrder(ctx, actor, row.Id, consent, wd.TONUSDTSuccessRule); err != nil {
				t.Fatal(err)
			}
			f.Intent.Key = chainsend.TONWithdrawalKey(row.Id)
			restoreRecoveryFixture(t, db, f)
			mustExec(t, db, "UPDATE usd_withdrawal SET status='executing',ton_intent_id=(SELECT id FROM chain_send_intent WHERE request_key=?),tx_signature=? WHERE id=?", f.Intent.Key, f.Intent.BodyHash, row.Id)
			if scenario != "shortfall" && !bounced {
				// Synthetic variant with the same fee delta and sufficient TON. Attribution awaits review.
				var p struct {
					Transactions []map[string]any `json:"transactions"`
				}
				if err = json.Unmarshal(f.Evidence.Dispatch, &p); err != nil {
					t.Fatal(err)
				}
				tx := p.Transactions[0]
				tx["account_state_before"].(map[string]any)["balance"] = "100000000"
				tx["account_state_after"].(map[string]any)["balance"] = "99625785"
				f.Evidence.Dispatch, _ = json.Marshal(p)
			}
			fake := recoveryFixtureSource(t, f)
			conn := sqlx.NewSqlConnFromDB(db)
			var src chainreceipt.TONSource = fake
			if (scenario == "shortfall" || bounced) && os.Getenv("DEXWALLET_TEST_TON_FAILED_RECEIPT") == "1" {
				node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com", TestUSDTContract: f.Intent.Jetton.Master, APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer node.Close()
				src = node
			}
			receipts := chainreceipt.NewTON(conn, tx, src)
			out := tonSender(t, db, tx, f.Wallet, nil, tonSendBroadcast(tonNoBroadcast))
			out.WithWithdrawalSettlement(s.SettleTON, s.FailTON)
			out.WithJettonWithdrawalSettlement(s.SettleTONUSDT)
			funds := func(expected, held string) {
				t.Helper()
				var a, h decimal.Decimal
				if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); err != nil || a.StringFixed(2) != expected || h.StringFixed(2) != held {
					t.Fatal(a, h, err)
				}
			}
			funds(available, total)
			if scenario == "ordinary" {
				saved := fake.proof.Dispatch
				fake.proof.Dispatch = bytes.Replace(saved, []byte(`"finality":"finalized"`), []byte(`"finality":"pending"`), 1)
				if _, err := out.Step(ctx, f.Intent.Key, receipts); !errors.Is(err, chainreceipt.ErrTONWithdrawalObserved) {
					t.Fatal("unfinalized", err)
				}
				funds(available, total)
				fake.proof.Dispatch = saved
			}
			for range 2 {
				if _, err := out.Step(ctx, f.Intent.Key, receipts); !errors.Is(err, chainsend.ErrTONWithdrawalFailed) {
					t.Fatal("failure reconciliation", err)
				}
			}
			got, err := s.Detail(ctx, 1, row.Id)
			if err != nil || got.TonReceiptHash != receipt || got.FailureFeeAtoms.Decimal.String() != fee || got.TonFailureStorageNano.Decimal.String() != storage || got.TonActualFundingNano.Valid || !json.Valid([]byte(got.FailureEvidence.String)) {
				t.Fatal("failed Jetton evidence", err)
			}
			switch scenario {
			case "shortfall", "legacy", "bounce":
				want := wd.PlatformFault
				if scenario == "legacy" {
					want = wd.NoCharge
				}
				if got.Status != wd.Failed || got.FailureDecision != want || got.FailureFeeHoldId.Valid {
					t.Fatal(got.Status, got.FailureDecision)
				}
				funds("5.00", "0.00")
			default:
				if got.Status != wd.FailureReview || !got.FailureFeeHoldId.Valid {
					t.Fatal(got.Status)
				}
				funds("4.97", "0.03")
				mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES(1,'jetton-review@example.test','unused')")
				decision := wd.OrdinaryFailure
				if scenario == "platform" {
					decision = wd.PlatformFault
				}
				for i := range 2 {
					err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						_, changed, e := s.ReviewInSession(ctx, session, row.Id, 1, decision, "verified cause")
						if e == nil && changed != (i == 0) {
							t.Error("duplicate review")
						}
						return e
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				if scenario == "ordinary" {
					funds("4.97", "0.00")
				} else {
					funds("5.00", "0.00")
				}
			}
		})
	}
}
