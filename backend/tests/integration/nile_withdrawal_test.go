//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/risk"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/mr-tron/base58"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestNileTRXWithdrawalSettlement(t *testing.T) {
	for _, tc := range []struct{ name, decision, available string }{
		{"burn_above_cap", "", "4.70"},
		{"ordinary", wd.OrdinaryFailure, "4.92"},
		{"platform", wd.PlatformFault, "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := loadTRONPayout(t, "withdrawal-trx")
			db, _ := userDatabase(t, "wd_nile_"+tc.name)
			q := &executionQuote{terms: chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.3"), NetAtoms: decimal.NewFromInt(c.Intent.Sun), FeeAtoms: decimal.NewFromInt(267000), RateSource: "test_sheet", RateVersion: "fixture", ExpiresAt: time.Now().Add(time.Minute)}}
			cfg := &wd.Config{EnableNileTRX: true, NileTRXPreviewTreasury: c.Intent.Sender, MinUSD: "0.30", MaxUSD: "0.30", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
			s, tx := fundedWithdrawalService(t, db, q, cfg)
			id := originalWithdrawalAmount(t, db, s, chainassets.TRONNileTRX, c.Intent.Recipient, wd.NileTRXFeeRule, "0.30")
			k := chainsend.TRONWithdrawalKey(id)
			c.Intent.RequestKey = k
			restoreTRONPayout(t, db, c.Intent, chainsend.Submitted)
			src := &tronReceiptSource{proof: c.Evidence}
			conn := sqlx.NewSqlConnFromDB(db)
			payout, err := chainsend.NewTRON(conn, c.Intent.Sender, &tronSendNode{submit: func(tronnative.Signed) error { t.Fatal("replayed authorization broadcast"); return nil }}, chainreceipt.NewTRON(conn, tx, src))
			if err != nil {
				t.Fatal(err)
			}
			p, err := payout.Find(ctx, k)
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "UPDATE usd_withdrawal SET tron_payout_id=?,tx_signature=?,status='executing' WHERE id=?", p.Id, p.TxId, id)
			if _, err = payout.Step(ctx, k); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("dispatched without settlement handler", err)
			}
			payout.WithWithdrawalSettlement(s.SettleNileTRX)
			balances := func(available, held string) {
				t.Helper()
				var a, h decimal.Decimal
				if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); err != nil || a.StringFixed(2) != available || h.StringFixed(2) != held {
					t.Fatal(a, h, err)
				}
			}
			// Mutate only the node responses. No private key or broadcast is used.
			editBaseJSON(t, &src.proof.Info, func(m map[string]any) {
				m["fee"] = 300000
				if tc.decision != "" {
					m["result"] = "FAILED"
				}
			})
			if _, err = payout.Step(ctx, k); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
				t.Fatal("accepted unexplained fee", err)
			}
			balances("4.70", "0.30")
			editBaseJSON(t, &src.proof.Info, func(m map[string]any) { m["receipt"] = map[string]any{"net_fee": 300000} })
			if tc.decision != "" {
				ret := []any{map[string]any{"ret": "FAILED", "contractRet": "TRANSFER_FAILED"}}
				editBaseJSON(t, &src.proof.Transaction, func(m map[string]any) { m["ret"] = ret })
				if _, err = payout.Step(ctx, k); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
					t.Fatal("accepted failure contradicting inclusion block", err)
				}
				balances("4.70", "0.30")
				editBaseJSON(t, &src.proof.Block, func(m map[string]any) {
					for _, tx := range m["transactions"].([]any) {
						v := tx.(map[string]any)
						if v["txID"] == p.TxId {
							v["ret"] = ret
						}
					}
				})
			}
			results := make(chan error, 2)
			for range 2 {
				go func() { _, e := payout.Step(ctx, k); results <- e }()
			}
			for range 2 {
				if e := <-results; e != nil {
					t.Fatal(e)
				}
			}
			r, err := s.Detail(ctx, 1, id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.decision == "" {
				if r.Status != wd.Completed || !r.ActualFeeAtoms.Valid || r.ActualFeeAtoms.Decimal.String() != "300000" {
					t.Fatal(r.Status, r.ActualFeeAtoms)
				}
			} else {
				if r.Status != wd.FailureReview || !r.FailureFeeAtoms.Valid || r.FailureFeeAtoms.Decimal.String() != "300000" {
					t.Fatal(r.Status, r.FailureFeeAtoms)
				}
				var events int
				if err = db.QueryRow("SELECT COUNT(*) FROM chain_transfer_event").Scan(&events); err != nil || events != 0 {
					t.Fatal(events, err)
				}
				balances("4.92", "0.08")
				mustExec(t, db, "INSERT INTO admin_user(id,email,password_hash) VALUES (1,'nile@example.test','unused')")
				for i := range 2 {
					err = tx.TransactCtx(ctx, func(ctx context.Context, session sqlx.Session) error {
						_, changed, e := s.ReviewInSession(ctx, session, id, 1, tc.decision, "reviewed Nile failure")
						if e == nil && changed != (i == 0) {
							t.Fatal("duplicate decision")
						}
						return e
					})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err = payout.Step(ctx, k); err != nil {
				t.Fatal(err)
			}
			balances(tc.available, "0.00")
		})
	}
}

func TestNileTRXWithdrawalMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "wd_nile_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, v := range []uint{55, 56, 55, 56} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES (1,'nile')")
	mustExec(t, db, "INSERT INTO usd_withdrawal(user_id,asset_id,sender,recipient,total_usd,usd_per_coin,net_atoms,fee_atoms,estimated_fee_atoms,rate_source,rate_version,expires_at,status,failure_fee_rule) VALUES(1,?,'sender','recipient',0.30,0.30,733000,267000,0,'test_sheet','v1',UTC_TIMESTAMP(3),'quoted',?)", chainassets.TRONNileTRX, wd.NileTRXFeeRule)
	if err = m.Migrate(55); err == nil {
		t.Fatal("downgraded over a Nile quote")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM usd_withdrawal WHERE asset_id=? AND net_atoms=733000 AND fee_atoms=267000 AND estimated_fee_atoms=0 AND tron_payout_id IS NULL", chainassets.TRONNileTRX).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

type nileSigningCheck struct {
	executionQuote
	err error
}

func (q *nileSigningCheck) CheckNileTRXWithdrawal(context.Context, string, string, decimal.Decimal, decimal.Decimal, decimal.Decimal, string) (tronnative.Transfer, time.Time, error) {
	return tronnative.Transfer{}, time.Time{}, q.err
}

func TestNileTRXWithdrawalRequote(t *testing.T) {
	ctx := context.Background()
	db, _ := userDatabase(t, "wd_nile_requote")
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	payload := append([]byte{0x41}, crypto.PubkeyToAddress(key.PublicKey).Bytes()...)
	first := sha256.Sum256(payload)
	checksum := sha256.Sum256(first[:])
	sender := base58.Encode(append(payload, checksum[:4]...))
	q := &nileSigningCheck{}
	q.terms = chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.30"), NetAtoms: decimal.NewFromInt(733000), FeeAtoms: decimal.NewFromInt(267000), RateSource: "test_sheet", RateVersion: "fixture", ExpiresAt: time.Now().Add(time.Minute)}
	cfg := &wd.Config{EnableNileTRX: true, NileTRXPreviewTreasury: sender, MinUSD: "0.30", MaxUSD: "0.30", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	s, tx := fundedWithdrawalService(t, db, q, cfg)
	id := originalWithdrawalAmount(t, db, s, chainassets.TRONNileTRX, nileWithdrawalRecipient, wd.NileTRXFeeRule, "0.30")
	conn := sqlx.NewSqlConnFromDB(db)
	out, err := chainsend.NewTRON(conn, sender, &tronSendNode{}, chainreceipt.NewTRON(conn, tx, &tronReceiptSource{}))
	if err != nil {
		t.Fatal(err)
	}
	q.err = errors.New("Nile node unavailable")
	if _, err = s.AuthorizeNileTRX(ctx, id, nileWithdrawalRecipient, "0.30", key, out); !errors.Is(err, q.err) {
		t.Fatal(err)
	}
	pending, err := s.Detail(ctx, 1, id)
	if err != nil || pending.Status != wd.Ready || pending.TronPayoutId.Valid {
		t.Fatal(pending, err)
	}
	q.err = chainassets.ErrNileWithdrawalTermsChanged
	r, err := s.AuthorizeNileTRX(ctx, id, nileWithdrawalRecipient, "0.30", key, out)
	if err != nil || r.Status != wd.Requote || r.TronPayoutId.Valid || r.TxSignature != "" {
		t.Fatal(r, err)
	}
	var available, held decimal.Decimal
	var payouts int
	if err = db.QueryRow("SELECT balance,held_balance,(SELECT COUNT(*) FROM tron_payout) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held, &payouts); err != nil || available.StringFixed(2) != "5.00" || !held.IsZero() || payouts != 0 {
		t.Fatal(available, held, payouts, err)
	}
}
