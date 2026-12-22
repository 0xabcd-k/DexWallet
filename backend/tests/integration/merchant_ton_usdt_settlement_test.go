//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type tonMerchantJettonQuote struct {
	settlementRates
	settlementFunds
	price   decimal.Decimal
	funding int64
}

func (q tonMerchantJettonQuote) CheckTONUSDTSettlement(_ context.Context, c chainassets.TONWithdrawalConfig, recipient, key string, atoms int64) (chainassets.TONUSDTWithdrawalPreview, error) {
	return chainassets.TONUSDTWithdrawalPreview{Sender: c.Treasury, Recipient: recipient, PublicKey: key, NetUSDT: decimal.New(atoms, -6), NetworkFee: decimal.New(2771941, -9),
		AccountFunding: decimal.New(q.funding, -9), Budget: decimal.New(c.JettonFeeBudgetNano, -9), ExpiresAt: time.Now().Add(time.Minute)}, nil
}

func (q tonMerchantJettonQuote) PreviewTONUSDTSettlement(ctx context.Context, _ int64, c chainassets.TONWithdrawalConfig, recipient, key string, total decimal.Decimal) (chainassets.TONUSDTWithdrawalPreview, error) {
	ton := decimal.NewFromInt(200)
	atoms, _ := total.Sub(decimal.New(c.JettonFeeBudgetNano, -9).Mul(ton)).Shift(6).QuoRem(q.price, 0)
	v, err := q.CheckTONUSDTSettlement(ctx, c, recipient, key, atoms.IntPart())
	v.USDPerTON, v.USDPerUSDT, v.RateSource, v.RateVersion = ton, q.price, "fixture", "test"
	return v, err
}

func TestMerchantTONUSDTSettlementConsent(t *testing.T) {
	f := recoverySample(t, "ton-jetton-send")
	ctx, db, ledger, s, preview := settlementTreasuryFixture(t, "ton_usdt_terms", true, f.Intent.Sender, chainassets.TONDepositTestUSDT)
	seedSettlementPayable(t, ctx, db, ledger, s, chainassets.TONDepositTestUSDT, f.Intent.Recipient)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	admin := bo.Actor{Realm: bo.Super}
	chain := tonMerchantJettonQuote{price: decimal.NewFromInt(90)}
	readonly, err := preview.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
	if err != nil || readonly.Id != 0 || readonly.NetTokenAtoms != 100000 || readonly.EstimatedFundingNano != 0 {
		t.Fatal("preview", readonly, err)
	}
	r, err := s.QuoteSolSettlement(ctx, merchant, chain, 1, "10")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Idx(bo.SolSettlementRealm, r.Id)
	if err != nil {
		t.Fatal(err)
	}
	consent := bo.SettlementConsent{FeePolicy: bo.TONUSDTSettlementGasPolicy}
	if _, err = s.ApplySolSettlement(ctx, merchant, id, bo.SettlementConsent{FeePolicy: bo.TONSettlementGasPolicy}); err == nil {
		t.Fatal("accepted native terms")
	}
	tonMerchantBalances(t, db, "12.50", "0", 0, 0)
	r, err = s.ApplySolSettlement(ctx, merchant, id, consent)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.Idx(bo.SolSettlementQuoteRealm, r.AcceptedQuoteId.Int64)
	if err != nil {
		t.Fatal(err)
	}
	chain.funding = 974433
	if _, err = s.ApproveSolSettlement(ctx, admin, chain, id, q, "check original reserve"); err == nil {
		t.Fatal("new funding requires fresh consent")
	}
	draft, err := s.RequoteSolSettlement(ctx, merchant, chain, id, q)
	if err != nil || draft.Recipient != f.Intent.Recipient || draft.EstimatedFundingNano != chain.funding {
		t.Fatal(draft, err)
	}
	q, err = s.Idx(bo.SolSettlementQuoteRealm, draft.AcceptedQuoteId.Int64)
	if err != nil {
		t.Fatal(err)
	}
	for _, funding := range []string{"", "0.000974432"} {
		consent.EstimatedFundingTON = funding
		if _, err = s.ConfirmSolSettlement(ctx, merchant, id, q, consent); err == nil {
			t.Fatal("accepted missing or changed reserve", funding)
		}
	}
	consent.EstimatedFundingTON = "0.000974433"
	for range 2 {
		r, err = s.ConfirmSolSettlement(ctx, merchant, id, q, consent)
		if err != nil || r.EstimatedFundingNano != chain.funding {
			t.Fatal("confirm", r, err)
		}
	}
	chain.funding = 0
	if _, err = s.ApproveSolSettlement(ctx, admin, chain, id, q, "funding no longer needed"); err != nil {
		t.Fatal(err)
	}
	tonMerchantBalances(t, db, "12.50", "10", 0, 0)
}

// Recreate the original v4 external message directly from the archived
// dispatch. No private key or network client is used for these receipts.
func merchantJettonDelivery(t *testing.T, name string) recoveryFixture {
	t.Helper()
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-jetton-withdrawal-cost.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct {
		Name     string
		Request  chainreceipt.TONJettonSentRequest
		Evidence chainassets.TONEvidence
	}
	if err = json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	for _, sample := range samples {
		if sample.Name != name {
			continue
		}
		f := recoverySample(t, "ton-jetton-send")
		q := sample.Request
		f.Intent.Recipient, f.Intent.Atoms, f.Intent.BodyHash, f.Intent.Jetton.QueryID = q.Recipient, q.Atoms, q.BodyHash, q.QueryID
		f.Evidence = sample.Evidence
		body, ext := recoveryEnvelope(t, f)
		payload := body.BeginParse()
		payload.MustLoadSlice(512)
		f.Intent.PayloadHash = hex.EncodeToString(payload.MustToCell().Hash())
		f.Intent.MessageHash = hex.EncodeToString(ext.Hash())
		payload.MustLoadUInt(32)
		f.Intent.ValidUntil = uint32(payload.MustLoadUInt(32))
		f.Intent.Seqno = uint32(payload.MustLoadUInt(32))
		return f
	}
	t.Fatal("missing delivery fixture", name)
	return recoveryFixture{}
}

func TestMerchantTONUSDTSettlementExecution(t *testing.T) {
	for _, kind := range []string{"first", "repeat", "unexpected", "prepaid", "ordinary", "shortfall", "bounce"} {
		t.Run(kind, func(t *testing.T) {
			// A recipient account can change after signing. Only observed,
			// previously authorized funding may enter the merchant charge.
			first := kind == "first" || kind == "unexpected"
			repeat := kind == "repeat" || kind == "prepaid"
			var f recoveryFixture
			if first {
				f = merchantJettonDelivery(t, "first")
			} else if repeat {
				f = merchantJettonDelivery(t, "repeat")
			} else if kind == "bounce" {
				f = recoverySample(t, "ton-jetton-withdrawal-bounce")
			} else {
				f = recoverySample(t, "ton-jetton-withdrawal-skipped")
			}
			if kind == "ordinary" {
				// Preserve the actual fee and failure while removing the treasury shortfall.
				var page struct {
					Transactions []map[string]any `json:"transactions"`
				}
				if err := json.Unmarshal(f.Evidence.Dispatch, &page); err != nil {
					t.Fatal(err)
				}
				dispatch := page.Transactions[0]
				dispatch["account_state_before"].(map[string]any)["balance"] = "100000000"
				dispatch["account_state_after"].(map[string]any)["balance"] = "99625785"
				f.Evidence.Dispatch, _ = json.Marshal(page)
			}
			ctx, db, ledger, s, _ := settlementTreasuryFixture(t, "ton_usdt_"+kind, true, f.Intent.Sender, chainassets.TONDepositTestUSDT)
			seedSettlementPayable(t, ctx, db, ledger, s, chainassets.TONDepositTestUSDT, f.Intent.Recipient)
			// The fixed $9 principal must match the amount in the historical signed message.
			chain := tonMerchantJettonQuote{price: decimal.NewFromInt(9000000).Div(decimal.RequireFromString(f.Intent.Atoms)).Truncate(8), funding: 974433}
			if kind == "repeat" || kind == "unexpected" {
				chain.funding = 0
			}
			id, _, r := submitSettlementWithKey(t, ctx, s, chain, bo.SettlementConsent{FeePolicy: bo.TONUSDTSettlementGasPolicy}, "")
			if fmt.Sprint(r.NetTokenAtoms) != f.Intent.Atoms {
				t.Fatal("wrong token amount", r.NetTokenAtoms)
			}
			key := fmt.Sprintf("%s%d:0", chainsend.MerchantSettlementPrefix, r.AcceptedQuoteId.Int64)
			f.Intent.Key = key
			restoreRecoveryFixture(t, db, f)
			exec := s.TONSettlements()
			tx := transaction.New(db)
			source := recoveryFixtureSource(t, f)
			receipts := chainreceipt.NewTON(sqlx.NewSqlConnFromDB(db), tx, source)
			out := tonSender(t, db, tx, f.Wallet, nil, tonSendBroadcast(tonNoBroadcast))
			out.WithMerchantSettlement(exec.Settle, exec.SettleUSDT, exec.Fail)
			if _, err := out.Step(ctx, key, receipts); !errors.Is(err, chainsend.ErrConflict) {
				t.Fatal("unbound", err)
			}
			mustExec(t, db, `INSERT INTO merchant_ton_settlement_attempt(intent_id,settlement_id,quote_id,budget_nano)
 SELECT id,?,?,? FROM chain_send_intent WHERE request_key=?`, r.Id, r.AcceptedQuoteId.Int64, r.FeeCapNano, key)
			mustExec(t, db, `UPDATE merchant_sol_settlement SET state='paying',ton_intent_id=(SELECT id FROM chain_send_intent WHERE request_key=?),payout_signature=? WHERE id=?`, key, f.Intent.BodyHash, r.Id)
			if kind == "ordinary" {
				saved := source.proof.Dispatch
				source.proof.Dispatch = bytes.Replace(saved, []byte(`"finality":"finalized"`), []byte(`"finality":"pending"`), 1)
				if _, err := out.Step(ctx, key, receipts); !errors.Is(err, chainreceipt.ErrTONWithdrawalObserved) {
					t.Fatal("pending", err)
				}
				source.proof.Dispatch = saved
				tonMerchantBalances(t, db, "12.50", "10", 0, 0)
			}
			if kind == "first" {
				mustExec(t, db, "ALTER TABLE merchant_sol_settlement ADD CONSTRAINT prevent_settlement CHECK (state<>'settled')")
				if _, err := out.Step(ctx, key, receipts); err == nil {
					t.Fatal("expected rollback")
				}
				tonMerchantBalances(t, db, "12.50", "10", 0, 0)
				mustExec(t, db, "ALTER TABLE merchant_sol_settlement DROP CHECK prevent_settlement")
			}
			worker, err := chainsend.NewRecovery(db, out, receipts, recoveryConfig(f.Wallet))
			if err != nil {
				t.Fatal(err)
			}
			if worked, e := worker.RunOne(ctx); !worked || e != nil {
				t.Fatal("recover", worked, e)
			}
			r, err = exec.Find(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if first || repeat {
				fee, storage, funding := int64(2771941), int64(34), int64(974433)
				if repeat {
					fee, storage, funding = 2771953, 27, 0
				}
				used, charge, balance := fee, "9.55", "2.95"
				if kind == "first" {
					used, charge, balance = fee+funding, "9.74", "2.76"
				}
				if r.State != bo.SettlementSettled || r.NetworkFeeNano != fee || r.PlatformStorageNano != storage || r.ActualFundingNano != funding || r.UsedFeeNano != used || r.ChargedUsd.StringFixed(2) != charge {
					t.Fatal("wrong debit", r)
				}
				source.lookup = func(context.Context) (chainassets.TONEvidence, error) {
					return chainassets.TONEvidence{}, errors.New("RPC offline")
				}
				if _, err = out.Step(ctx, key, receipts); err != nil {
					t.Fatal("archived replay", err)
				}
				mustExec(t, db, "UPDATE merchant_ton_settlement_attempt SET jetton_evidence='{}' WHERE intent_id=?", r.TonIntentId.Int64)
				if _, err = out.Step(ctx, key, receipts); err == nil {
					t.Fatal("accepted malformed evidence")
				}
				tonMerchantBalances(t, db, balance, "0", 1, 0)
				return
			}
			fee, storage := int64(374201), int64(14)
			if kind == "bounce" {
				fee, storage = 748404, 167
			}
			if r.State != bo.SettlementFeeReview || r.NetworkFeeNano != fee || r.PlatformStorageNano != storage || r.ActualFundingNano != 0 || r.UsedFeeNano != 0 {
				t.Fatal("failure review", r)
			}
			tonMerchantBalances(t, db, "12.50", "10", 0, 0)
			dec := bo.TONSettlementDecision{Bearer: bo.TONFeeMerchant, Operator: "reviewer", Reason: "verified no token payment", Next: bo.SettlementRetryReady}
			if kind != "ordinary" {
				if _, err = exec.Assess(ctx, id, f.Intent.BodyHash, dec); err == nil {
					t.Fatal("charged treasury shortfall")
				}
				dec.Bearer, dec.Next = bo.TONFeePlatform, bo.SettlementFailed
			}
			for range 2 {
				if r, err = exec.Assess(ctx, id, f.Intent.BodyHash, dec); err != nil || r.State != dec.Next {
					t.Fatal(r, err)
				}
			}
			if kind == "ordinary" {
				if r.FeeCapNano-r.UsedFeeNano != 4625799 || r.ChargedUsd.StringFixed(2) != "0.07" {
					t.Fatal("retry budget", r)
				}
				tonMerchantBalances(t, db, "12.43", "9.93", 0, 1)
			} else {
				tonMerchantBalances(t, db, "12.50", "0", 0, 0)
			}
		})
	}
}
