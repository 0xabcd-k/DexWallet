//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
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

type nileSettlementQuote struct{ executionQuote }

func (q *nileSettlementQuote) QuoteNileUSDTWithdrawal(context.Context, int64, string, string, decimal.Decimal, int64) (chainassets.WithdrawalTerms, error) {
	return q.terms, nil
}
func TestNileTRXWithdrawalSettlement(t *testing.T)  { checkNileSettlement(t, false) }
func TestNileUSDTWithdrawalSettlement(t *testing.T) { checkNileSettlement(t, true) }

func checkNileSettlement(t *testing.T, token bool) {
	fixture, total, rule := "withdrawal-trx", "0.30", wd.NileTRXFeeRule
	frozenAvailable, reviewAvailable, reviewHeld, actual := "4.70", "4.92", "0.08", int64(300000)
	successAvailable := "4.70"
	if token {
		fixture, total, rule = "withdrawal-usdt", "1.01", wd.NileUSDTFeeRule
		frozenAvailable, reviewAvailable, reviewHeld, actual = "3.99", "4.00", "1.00", 3665000
		successAvailable = "4.00"
	}

	for _, tc := range []struct{ name, decision, available string }{
		{"burn_above_cap", "", successAvailable},
		{"ordinary", wd.OrdinaryFailure, reviewAvailable},
		{"platform", wd.PlatformFault, "5.00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := loadTRONPayout(t, fixture)
			db, _ := userDatabase(t, "wd_"+strings.TrimPrefix(fixture, "withdrawal-")+"_"+tc.name)
			q := &executionQuote{terms: chainassets.WithdrawalTerms{Rate: decimal.RequireFromString("0.3"), NetAtoms: decimal.NewFromInt(c.Intent.Sun), FeeAtoms: decimal.NewFromInt(267000), RateSource: "test_sheet", RateVersion: "fixture", ExpiresAt: time.Now().Add(time.Minute)}}
			cfg := &wd.Config{EnableNileTRX: true, NileTRXPreviewTreasury: c.Intent.Sender, MinUSD: "0.30", MaxUSD: "0.30", Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
			if token {
				cfg.EnableNileTRX = false
				cfg.NileUSDTEnergyLimitSun = c.Intent.FeeLimitSun
				cfg.MinUSD, cfg.MaxUSD = total, total
				q.terms.NetAtoms = decimal.RequireFromString(c.Intent.TokenAtoms)
				q.terms.Rate, q.terms.GasRate = decimal.RequireFromString("0.98"), q.terms.Rate
				q.terms.FeeAtoms = decimal.NewFromInt(3345000)
				q.terms.EstimatedFeeAtoms, q.terms.EstimatedEnergySun = decimal.NewFromInt(1810000), 1465000
			}
			s, tx := fundedWithdrawalService(t, db, &nileSettlementQuote{*q}, cfg)
			id := originalWithdrawalAmount(t, db, s, c.Intent.AssetId, c.Intent.Recipient, rule, total)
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
			payout.WithWithdrawalSettlement(s.SettleNile)
			balances := func(available, held string) {
				t.Helper()
				var a, h decimal.Decimal
				if err := db.QueryRow("SELECT balance,held_balance FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&a, &h); err != nil || a.StringFixed(2) != available || h.StringFixed(2) != held {
					t.Fatal(a, h, err)
				}
			}
			if token {
				// The JSON view must corroborate the fee_limit in the retained signed bytes.
				editBaseJSON(t, &src.proof.Transaction, func(m map[string]any) { m["raw_data"].(map[string]any)["fee_limit"] = p.FeeLimitSun + 1 })
				if _, err = payout.Step(ctx, k); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
					t.Fatal("accepted mismatched signed Energy cap", err)
				}
				balances(frozenAvailable, total)
				src.proof.Transaction = c.Evidence.Transaction
			}
			// Mutate only the node responses. No private key or broadcast is used.
			editBaseJSON(t, &src.proof.Info, func(m map[string]any) {
				m["fee"] = actual
				if tc.decision != "" {
					m["result"] = "FAILED"
				}
			})
			if _, err = payout.Step(ctx, k); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
				t.Fatal("accepted unexplained fee", err)
			}
			balances(frozenAvailable, total)
			editBaseJSON(t, &src.proof.Info, func(m map[string]any) {
				if token {
					receipt := m["receipt"].(map[string]any)
					receipt["net_fee"] = actual - 1465000
					if tc.decision != "" {
						receipt["result"] = "REVERT"
						delete(m, "log")
					}
				} else {
					m["receipt"] = map[string]any{"net_fee": actual}
				}
			})
			if tc.decision != "" {
				vmResult := "TRANSFER_FAILED"
				if token {
					vmResult = "REVERT"
				}
				ret := []any{map[string]any{"ret": "FAILED", "contractRet": vmResult}}
				editBaseJSON(t, &src.proof.Transaction, func(m map[string]any) { m["ret"] = ret })
				if _, err = payout.Step(ctx, k); !errors.Is(err, chainreceipt.ErrInvalidEvidence) {
					t.Fatal("accepted failure contradicting inclusion block", err)
				}
				balances(frozenAvailable, total)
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
				if r.Status != wd.Completed || !r.ActualFeeAtoms.Valid || !r.ActualFeeAtoms.Decimal.Equal(decimal.NewFromInt(actual)) {
					t.Fatal(r.Status, r.ActualFeeAtoms)
				}
			} else {
				if r.Status != wd.FailureReview || !r.FailureFeeAtoms.Valid || !r.FailureFeeAtoms.Decimal.Equal(decimal.NewFromInt(actual)) {
					t.Fatal(r.Status, r.FailureFeeAtoms)
				}
				var events int
				if err = db.QueryRow("SELECT COUNT(*) FROM chain_transfer_event").Scan(&events); err != nil || events != 0 {
					t.Fatal(events, err)
				}
				balances(reviewAvailable, reviewHeld)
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
	for _, v := range []uint{55, 56, 55, 56, 57, 56} {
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

func TestNileUSDTWithdrawalMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "wd_usdt_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(57); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES (1,'nile')")
	mustExec(t, db, "INSERT INTO usd_withdrawal(user_id,asset_id,sender,recipient,total_usd,usd_per_coin,gas_usd_per_coin,net_atoms,fee_atoms,estimated_fee_atoms,energy_limit_sun,estimated_energy_sun,rate_source,rate_version,expires_at,status,failure_fee_rule) VALUES(1,?,'sender','recipient',1.01,0.98,0.30,6632,3345000,1810000,3000000,1465000,'test_sheet','v1',UTC_TIMESTAMP(3),'quoted',?)", chainassets.NileWithdrawalUSDT, wd.NileUSDTFeeRule)
	if err = m.Migrate(56); err == nil {
		t.Fatal("downgraded over a Nile test USDT order")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM usd_withdrawal WHERE asset_id=? AND energy_limit_sun=3000000 AND estimated_energy_sun=1465000", chainassets.NileWithdrawalUSDT).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

type nileSigningCheck struct {
	nileSettlementQuote
	err error
}

func (q *nileSigningCheck) CheckNileTRXWithdrawal(context.Context, string, string, decimal.Decimal, decimal.Decimal, decimal.Decimal, string, int64, bool) (tronnative.Transfer, time.Time, error) {
	return tronnative.Transfer{}, time.Time{}, q.err
}

func (q *nileSigningCheck) CheckNileUSDTWithdrawal(context.Context, string, string, chainassets.WithdrawalTerms, int64) (tronnative.Transfer, time.Time, error) {
	return tronnative.Transfer{}, time.Time{}, q.err
}

func TestNileTRXWithdrawalRequote(t *testing.T)  { checkNileRequote(t, false) }
func TestNileUSDTWithdrawalRequote(t *testing.T) { checkNileRequote(t, true) }
func checkNileRequote(t *testing.T, token bool) {
	label, asset, total, rule := "wd_nile_requote", chainassets.TRONNileTRX, "0.30", wd.NileTRXFeeRule
	if token {
		label, asset, total, rule = "wd_usdt_requote", chainassets.NileWithdrawalUSDT, "1.01", wd.NileUSDTFeeRule
	}

	ctx := context.Background()
	db, _ := userDatabase(t, label)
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
	cfg := &wd.Config{EnableNileTRX: true, NileTRXPreviewTreasury: sender, MinUSD: total, MaxUSD: total, Risk: risk.Config{Mode: risk.ModeMock, DefaultDecision: risk.Allow}}
	if token {
		cfg.NileUSDTEnergyLimitSun = 3000000
		cfg.EnableNileTRX = false
		q.terms.GasRate, q.terms.Rate = q.terms.Rate, decimal.RequireFromString("0.98")
		q.terms.NetAtoms, q.terms.FeeAtoms = decimal.NewFromInt(6632), decimal.NewFromInt(3345000)
	}
	s, tx := fundedWithdrawalService(t, db, q, cfg)
	id := originalWithdrawalAmount(t, db, s, asset, nileWithdrawalRecipient, rule, total)
	conn := sqlx.NewSqlConnFromDB(db)
	out, err := chainsend.NewTRON(conn, sender, &tronSendNode{}, chainreceipt.NewTRON(conn, tx, &tronReceiptSource{}))
	if err != nil {
		t.Fatal(err)
	}
	q.err = errors.New("Nile node unavailable")
	if _, err = s.AuthorizeNile(ctx, id, asset, nileWithdrawalRecipient, total, key, out); !errors.Is(err, q.err) {
		t.Fatal(err)
	}
	pending, err := s.Detail(ctx, 1, id)
	if err != nil || pending.Status != wd.Ready || pending.TronPayoutId.Valid {
		t.Fatal(pending, err)
	}
	q.err = chainassets.ErrNileWithdrawalTermsChanged
	r, err := s.AuthorizeNile(ctx, id, asset, nileWithdrawalRecipient, total, key, out)
	if err != nil || r.Status != wd.Requote || r.TronPayoutId.Valid || r.TxSignature != "" {
		t.Fatal(r, err)
	}
	var available, held decimal.Decimal
	var payouts int
	if err = db.QueryRow("SELECT balance,held_balance,(SELECT COUNT(*) FROM tron_payout) FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&available, &held, &payouts); err != nil || available.StringFixed(2) != "5.00" || !held.IsZero() || payouts != 0 {
		t.Fatal(available, held, payouts, err)
	}
}
