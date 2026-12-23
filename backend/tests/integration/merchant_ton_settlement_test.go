//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Use fixed historical signed messages. Only the rate is synthetic, chosen so
// that the $10 authorization yields exactly the recorded principal.
type tonMerchantQuote struct {
	settlementRates
	settlementFunds
	rate string
}

func (q tonMerchantQuote) PreviewTONWithdrawal(_ context.Context, _ int64, c chainassets.TONWithdrawalConfig, recipient, key string, total decimal.Decimal) (chainassets.TONWithdrawalPreview, error) {
	rate := decimal.RequireFromString(q.rate)
	gross, _ := total.Shift(9).QuoRem(rate, 0)
	sent := gross.Shift(-9).Sub(decimal.New(c.FeeBudgetNano, -9))
	return chainassets.TONWithdrawalPreview{Sender: c.Treasury, Recipient: recipient, PublicKey: key, Sent: sent, EstimatedGain: sent, PlatformFee: decimal.New(387735, -9),
		FeeBudget: decimal.New(c.FeeBudgetNano, -9), USDPerTON: rate, RateSource: "fixture", RateVersion: "test", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (q tonMerchantQuote) CheckTONSettlement(_ context.Context, c chainassets.TONWithdrawalConfig, recipient, key string, sent int64) (chainassets.TONWithdrawalPreview, error) {
	return chainassets.TONWithdrawalPreview{Sender: c.Treasury, Recipient: recipient, PublicKey: key, Sent: decimal.New(sent, -9), EstimatedGain: decimal.New(sent, -9), PlatformFee: decimal.New(387735, -9),
		FeeBudget: decimal.New(c.FeeBudgetNano, -9), ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func TestMerchantTONSettlementExecution(t *testing.T) {
	for _, kind := range []string{"delivery", "ordinary", "shortfall"} {
		t.Run(kind, func(t *testing.T) {
			fixture, price := "ton-withdrawal-skipped", "196.07843"
			if kind == "delivery" {
				fixture, price = "ton-v4-send", "909.0909"
			}
			f := recoverySample(t, fixture)
			if kind == "ordinary" {
				// Keep the verified failure and its exact fee, remove the treasury shortfall.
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
			ctx, db, ledger, s, preview := settlementTreasuryFixture(t, "ton_st_"+kind, true, f.Intent.Sender, chainassets.TONTestnetNative)
			seedSettlementPayable(t, ctx, db, ledger, s, chainassets.TONTestnetNative, f.Intent.Recipient)
			chain := tonMerchantQuote{rate: price}
			merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
			consent := bo.SettlementConsent{FeePolicy: bo.TONSettlementGasPolicy}
			readonly, err := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
			if err != nil || readonly.Id != 0 || fmt.Sprint(readonly.SentNano) != f.Intent.Atoms {
				t.Fatal("read-only preview", readonly, err)
			}
			id, q, r := submitSettlementWithKey(t, ctx, s, chain, consent, "")
			key := fmt.Sprintf("%s%d:0", chainsend.MerchantSettlementPrefix, r.AcceptedQuoteId.Int64)
			f.Intent.Key = key
			restoreRecoveryFixture(t, db, f)
			exec := s.TONSettlements()
			tx := transaction.New(db)
			source := recoveryFixtureSource(t, f)
			receipts := chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), tx, source)
			out := tonSender(t, db, tx, f.Wallet, nil, tonSendBroadcast(tonNoBroadcast))
			out.WithMerchantSettlement(exec.Settle, exec.SettleUSDT, exec.Fail)
			if _, err = out.Step(ctx, key, receipts); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("unbound transfer", err)
			}
			mustExec(t, db, `INSERT INTO merchant_ton_settlement_attempt(intent_id,settlement_id,quote_id,budget_nano)
 SELECT id,?,?,? FROM chain_send_intent WHERE request_key=?`, r.Id, r.AcceptedQuoteId.Int64, r.FeeCapNano, key)
			mustExec(t, db, `UPDATE merchant_sol_settlement SET state='paying',ton_intent_id=(SELECT id FROM chain_send_intent WHERE request_key=?),payout_signature=? WHERE id=?`, key, f.Intent.BodyHash, r.Id)
			if _, err = s.RequoteSolSettlement(ctx, merchant, chain, id, q); err == nil {
				t.Fatal("replaced signed payment")
			}
			if kind == "ordinary" {
				raw := source.proof.Parent
				source.proof.Parent = bytes.Replace(raw, []byte(`"finality":"finalized"`), []byte(`"finality":"pending"`), 1)
				if _, err = out.Step(ctx, key, receipts); !errors.Is(err, chainreceipt.ErrTONWithdrawalObserved) {
					t.Fatal("pending", err)
				}
				source.proof.Parent = raw
				tonMerchantBalances(t, db, "12.50", "10", 0, 0)
			}
			if kind == "delivery" {
				mustExec(t, db, "ALTER TABLE merchant_sol_settlement ADD CONSTRAINT fail_settlement CHECK (state<>'settled')")
				if _, err = out.Step(ctx, key, receipts); err == nil {
					t.Fatal("expected settlement rollback")
				}
				tonMerchantBalances(t, db, "12.50", "10", 0, 0)
				mustExec(t, db, "ALTER TABLE merchant_sol_settlement DROP CHECK fail_settlement")
			}
			worker, err := chainsend.NewRecovery(db, out, receipts, recoveryConfig(f.Wallet))
			if err != nil {
				t.Fatal(err)
			}
			if worked, e := worker.RunOne(ctx); !worked || e != nil {
				t.Fatal("original message recovery", worked, e)
			}
			r, err = exec.Find(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "delivery" {
				if r.State != bo.SettlementSettled || r.UsedFeeNano != 387735 || r.PlatformStorageNano != 8 || r.ActualGainNano != 9963591 || r.ChargedUsd.StringFixed(2) != "9.44" {
					t.Fatal("settled", r)
				}
				if _, err = out.Step(ctx, key, receipts); err != nil {
					t.Fatal("replay", err)
				}
				tonMerchantBalances(t, db, "3.06", "0", 1, 0)
				checkBalanced(t, ctx, s, reviewAdmin(t, db, s, testRun.Name("redis", "ton_st_"+kind)))
				return
			}
			if r.State != bo.SettlementFeeReview || r.NetworkFeeNano != 321602 || r.PlatformStorageNano != 51 || r.UsedFeeNano != 0 {
				t.Fatal("fee review", r)
			}
			tonMerchantBalances(t, db, "12.50", "10", 0, 0)
			decision := bo.TONSettlementDecision{Bearer: bo.TONFeeMerchant, Operator: "reviewer", Reason: "finalized without transfer", Next: bo.SettlementRetryReady}
			if kind == "shortfall" {
				if _, err = exec.Assess(ctx, id, f.Intent.BodyHash, decision); err == nil {
					t.Fatal("platform shortfall charged")
				}
				decision.Bearer, decision.Next = bo.TONFeePlatform, bo.SettlementFailed
			}
			for range 2 {
				if r, err = exec.Assess(ctx, id, f.Intent.BodyHash, decision); err != nil || r.State != decision.Next {
					t.Fatal(r, err)
				}
			}
			if kind == "shortfall" {
				tonMerchantBalances(t, db, "12.50", "0", 0, 0)
				return
			}
			if r.FeeCapNano-r.UsedFeeNano != 678398 || r.ChargedUsd.StringFixed(2) != "0.06" {
				t.Fatal("failed fee budget", r)
			}
			tonMerchantBalances(t, db, "12.44", "9.94", 0, 1)
			checkBalanced(t, ctx, s, reviewAdmin(t, db, s, testRun.Name("redis", "ton_st_"+kind)))
			chain.rate = "903.63636"
			draft, err := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
			if err != nil || draft.Recipient != f.Intent.Recipient || draft.SentNano != 10000000 {
				t.Fatal("remaining budget quote", draft, err)
			}
			q, err = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ConfirmSolSettlement(ctx, merchant, id, q, bo.SettlementConsent{}); err == nil {
				t.Fatal("missing consent")
			}
			r, err = s.ConfirmSolSettlement(ctx, merchant, id, q, consent)
			if err != nil || r.TonIntentId.Valid || r.State != bo.SettlementPending || r.NetworkFeeNano != 321602 || r.UsedFeeNano != 0 || r.PlatformStorageNano != 51 {
				t.Fatal("new authorization", r, err)
			}
			tonMerchantBalances(t, db, "12.44", "9.94", 0, 1)
		})
	}
}

func TestMerchantTONSettlementMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_st_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(124); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES(1,1,?,?,?,'approved'),(1,2,?,?,?,'approved')", chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient, chainassets.TONTestnet, chainassets.TONTestnetNative, "0:"+strings.Repeat("1", 64))
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,net_sun,fee_cap_sun,usd_per_trx)
 VALUES(1,1,?,?,?,?,10,'','fixture','trx',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted',733000,267000,'10')`, chainassets.TRONNile, chainassets.TRONNileTRX, nileWithdrawalRecipient, nileWithdrawalSender)
	for _, version := range []uint{125, 124, 125} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err = db.QueryRow("SELECT net_sun=733000 AND fee_cap_sun=267000 FROM merchant_sol_settlement WHERE address_version=1").Scan(&ok); err != nil || !ok {
			t.Fatal("lost TRX terms", err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_settlement(merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,usd_per_ton,sent_nano,fee_cap_nano,estimated_gain_nano)
 VALUES(1,2,?,?,?,?,10,'','fixture','ton',0,0,UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,'quoted','1000',9000000,1000000,8990000)`, chainassets.TONTestnet, chainassets.TONTestnetNative, "0:"+strings.Repeat("1", 64), "0:"+strings.Repeat("2", 64))
	for _, bad := range []string{"net_sun=1", "usd_per_ton=''", "estimated_gain_nano=9000001", "estimated_fee_nano=1000001", "used_fee_nano=1", "actual_gain_nano=1"} {
		if _, err = db.Exec("UPDATE merchant_sol_settlement SET " + bad + " WHERE address_version=2"); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
			t.Fatal("invalid terms", bad, err)
		}
	}
	for _, version := range []uint{126, 125} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.Migrate(124); err == nil || !strings.Contains(err.Error(), "ck_sol_settlement_terms") {
		t.Fatal("unsafe downgrade", err)
	}
	var kept bool
	if err = db.QueryRow("SELECT sent_nano=9000000 AND fee_cap_nano=1000000 FROM merchant_sol_settlement WHERE address_version=2").Scan(&kept); err != nil || !kept {
		t.Fatal("lost TON terms", err)
	}
}
