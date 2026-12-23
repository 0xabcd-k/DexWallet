//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

type settlementReprice struct{ settlementRates }

func (rpc settlementReprice) QuoteWithdrawal(ctx context.Context, merchant int64, asset, sender, to string, total decimal.Decimal) (chainassets.WithdrawalTerms, error) {
	terms, err := rpc.settlementRates.QuoteWithdrawal(ctx, merchant, asset, sender, to, total)
	terms.Rate = decimal.NewFromInt(125)
	terms.GasRate = terms.Rate
	terms.RateVersion = "v2"
	terms.NetAtoms = decimal.NewFromInt(79995000)
	return terms, err
}

type settlementFunds struct {
	fee   int64
	check func()
}

func (p settlementFunds) SolReturnTransfer(_ context.Context, asset, sender, recipient, atoms string) (chainassets.SolReturnTransfer, error) {
	if p.check != nil {
		p.check()
	}
	if p.fee < 1 || asset != chainassets.SolanaDevnetSOL || sender != settlementTreasury || recipient != settlementWallet || atoms != "79995000" {
		return chainassets.SolReturnTransfer{}, errors.New("treasury unavailable or wrong terms")
	}
	return chainassets.SolReturnTransfer{Fee: p.fee}, nil
}

func (settlementFunds) CheckNileUSDTTransfer(context.Context, string, string, string, decimal.Decimal, int64, bool) (chainassets.NileTransferPlan, error) {
	return chainassets.NileTransferPlan{}, errors.New("unexpected Nile USDT check for Solana")
}

func (settlementFunds) CheckTONUSDTSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONUSDTWithdrawalPreview, error) {
	panic("unexpected TON USDT check")
}

func (settlementFunds) CheckTONSettlement(context.Context, chainassets.TONWithdrawalConfig, string, string, int64) (chainassets.TONWithdrawalPreview, error) {
	panic("unexpected TON transfer")
}

func (settlementFunds) CheckNileTRXTransfer(context.Context, string, string, int64, decimal.Decimal, int64, bool) (chainassets.NileTransferPlan, error) {
	return chainassets.NileTransferPlan{}, errors.New("unexpected Nile check for Solana")
}

func (settlementFunds) CheckBaseSettlement(context.Context, chainassets.BaseSettlementTerms) (chainassets.BaseSettlementPlan, error) {
	return chainassets.BaseSettlementPlan{}, errors.New("unexpected Base treasury check for Solana")
}

func TestMerchantSolSettlementReview(t *testing.T) {
	ctx, db, _, s, disabled := settlementFixture(t, "sol_review", true)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	admin := bo.Actor{Realm: bo.Super}
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(1,20)")
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
 VALUES(1,1,?,?,?,'approved')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, settlementWallet)
	idx := func(kind bo.Realm, id int64) string {
		t.Helper()
		v, err := s.Idx(kind, id)
		if err != nil || v == "" {
			t.Fatal(kind, id, err)
		}
		return v
	}
	apply := func(policy string) (string, bo.SolSettlement) {
		t.Helper()
		draft, err := s.QuoteSolSettlement(ctx, merchant, settlementRates{}, 1, "10.00")
		if err != nil {
			t.Fatal(err)
		}
		id := idx(bo.SolSettlementRealm, draft.Id)
		r, err := s.ApplySolSettlement(ctx, merchant, id, bo.SettlementConsent{FeePolicy: policy})
		if err != nil || r.State != bo.SettlementPending || r.AcceptedQuoteId.Valid != (policy != "") {
			t.Fatal(r, err)
		}
		return id, r
	}
	checkFunds := func(held string) {
		t.Helper()
		f, err := s.OwnMerchantFunds(ctx, merchant)
		if err != nil || f.SettlementHeld.StringFixed(2) != held || f.Payable.StringFixed(2) != "20.00" {
			t.Fatal(f, err)
		}
	}
	legacy, old := apply("")
	id, r := apply(bo.SolSettlementGasPolicy)
	original := idx(bo.SolSettlementQuoteRealm, r.AcceptedQuoteId.Int64)
	checkFunds("20.00")
	// A newer default can neither redirect nor invalidate these two holds.
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
 VALUES(1,2,?,?,?,'approved')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, "7Njq3pBVPhZWEoRh8w22eC2KBcGUhhCvwFFitsyTg7A5")
	good := settlementFunds{fee: 5000}
	if _, err := s.ApproveSolSettlement(ctx, admin, good, legacy, "", "old"); err == nil {
		t.Fatal("legacy hold authorized")
	}
	if _, err := disabled.RequoteSolSettlement(ctx, merchant, settlementReprice{}, legacy, ""); err == nil {
		t.Fatal("disabled reprice")
	}
	requote := func(id, prev string) string {
		t.Helper()
		v, err := s.RequoteSolSettlement(ctx, merchant, settlementReprice{}, id, prev)
		if err != nil || v.AddressVersion != 1 || v.Recipient != settlementWallet || v.NetLamports != 79995000 || v.UsdPerSol != "125" {
			t.Fatal(v, err)
		}
		return idx(bo.SolSettlementQuoteRealm, v.AcceptedQuoteId.Int64)
	}
	confirm := func(id, q string) {
		t.Helper()
		v, err := s.ConfirmSolSettlement(ctx, merchant, id, q, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy})
		if err != nil || v.State != bo.SettlementPending || v.ReviewedAt.Valid || v.RequestedAt.Valid || v.NetLamports != 79995000 {
			t.Fatal(v, err)
		}
	}
	a, b := requote(legacy, ""), requote(legacy, "")
	if _, err := s.ConfirmSolSettlement(ctx, merchant, id, a, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy}); err == nil {
		t.Fatal("cross-application terms accepted")
	}
	if _, err := s.ConfirmSolSettlement(ctx, merchant, legacy, a, bo.SettlementConsent{}); err == nil {
		t.Fatal("fee policy omitted")
	}
	confirm(legacy, a)
	confirm(legacy, a)
	if _, err := s.ConfirmSolSettlement(ctx, merchant, legacy, b, bo.SettlementConsent{FeePolicy: bo.SolSettlementGasPolicy}); err == nil {
		t.Fatal("overwrote accepted terms")
	}
	if _, err := s.RejectSolSettlement(ctx, admin, legacy, bo.SettlementReview{Reason: "stale tab"}); err == nil {
		t.Fatal("old tab released hold")
	}
	if _, err := s.ApproveSolSettlement(ctx, merchant, good, legacy, a, "not admin"); err == nil {
		t.Fatal("merchant approved own settlement")
	}
	if _, err := s.RequestSolPayout(ctx, admin, good, legacy, a); err == nil {
		t.Fatal("request before approval")
	}
	for _, fee := range []int64{0, 5001} {
		if _, err := s.ApproveSolSettlement(ctx, admin, settlementFunds{fee: fee}, legacy, a, "reviewed"); err == nil {
			t.Fatal("unfunded or over cap", fee)
		}
	}
	for range 2 {
		v, err := s.ApproveSolSettlement(ctx, admin, good, legacy, a, "reviewed")
		if err != nil || v.State != bo.SettlementApproved {
			t.Fatal(v, err)
		}
	}
	checkFunds("20.00")
	// Expired terms are still held. New consent supersedes the prior approval.
	expire := func(id int64) {
		mustExec(t, db, `UPDATE merchant_sol_settlement_quote SET accepted_at=UTC_TIMESTAMP(3)-INTERVAL 2 MINUTE,
   expires_at=UTC_TIMESTAMP(3)-INTERVAL 1 MINUTE WHERE id=?`, id)
	}
	qid, _ := s.Decode(bo.SolSettlementQuoteRealm, a)
	expire(qid)
	if _, err := s.RequestSolPayout(ctx, admin, good, legacy, a); err == nil {
		t.Fatal("expired payout")
	}
	next := requote(legacy, a)
	confirm(legacy, next)
	if _, err := s.RequestSolPayout(ctx, admin, good, legacy, next); err == nil {
		t.Fatal("reused approval")
	}
	if _, err := s.ApproveSolSettlement(ctx, admin, good, legacy, a, "reviewed"); err == nil {
		t.Fatal("previous authorization accepted")
	}
	if _, err := s.ApproveSolSettlement(ctx, admin, good, legacy, next, "verify again"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RequestSolPayout(ctx, admin, settlementFunds{fee: 5001}, legacy, next); err == nil {
		t.Fatal("changed fee exceeded cap")
	}
	// Exercise the race between preflight and commit, without sleeping.
	changed := settlementFunds{fee: 5000, check: func() { mustExec(t, db, "UPDATE merchant_profile SET state='paused' WHERE id=1") }}
	if _, err := s.RequestSolPayout(ctx, admin, changed, legacy, next); err == nil {
		t.Fatal("paused merchant")
	}
	merchantIdx := idx(bo.MerchantProfile, 1)
	history, err := s.ManagedMerchantSettlements(ctx, admin, merchantIdx, 1, legacy)
	if err != nil || len(history) != 1 || history[0].Id != old.Id || history[0].State != bo.SettlementApproved || history[0].Recipient != settlementWallet {
		t.Fatal("paused settlement history", history, err)
	}
	if _, err = s.ManagedMerchantSettlements(ctx, merchant, merchantIdx, 1, legacy); err == nil {
		t.Fatal("merchant entered admin history")
	}
	checkFunds("20.00")
	mustExec(t, db, "UPDATE merchant_profile SET state='active' WHERE id=1")
	mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT test_request_rollback CHECK (action<>'request_sol_payout' OR result<>'success')")
	if _, err := s.RequestSolPayout(ctx, admin, good, legacy, next); err == nil {
		t.Fatal("unaudited payout task")
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK test_request_rollback")
	done := make(chan error, 2)
	for range 2 {
		go func() {
			v, e := s.RequestSolPayout(ctx, admin, good, legacy, next)
			if e == nil && (v.State != bo.SettlementRequested || !v.RequestedAt.Valid || v.RequestFeeLamports != 5000) {
				e = errors.New("wrong request result")
			}
			done <- e
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='request_sol_payout' AND target_id=? AND result='success' AND after_value=?", old.Id, bo.SettlementRequested+" quote="+next).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate requests", count, err)
	}
	if _, err := s.RejectSolSettlement(ctx, admin, legacy, bo.SettlementReview{QuoteIdx: next, ExpectedState: bo.SettlementRequested, Reason: "too late"}); err == nil {
		t.Fatal("release after request")
	}
	if _, err := s.RequoteSolSettlement(ctx, merchant, settlementReprice{}, legacy, next); err == nil {
		t.Fatal("active payout request displaced")
	}
	checkFunds("20.00")
	// Cancel a different, approved application before its manual request.
	other := requote(id, original)
	confirm(id, other)
	if _, err := s.ApproveSolSettlement(ctx, admin, good, id, other, "reviewed"); err != nil {
		t.Fatal(err)
	}
	if _, err := disabled.RejectSolSettlement(ctx, admin, id, bo.SettlementReview{QuoteIdx: other, ExpectedState: bo.SettlementApproved, Reason: "cancel"}); err != nil {
		t.Fatal(err)
	}
	checkFunds("10.00")
	queue, err := s.PendingSolSettlements(ctx, admin, bo.QueuePage{Page: 1})
	if err != nil || len(queue) != 1 || queue[0].State != bo.SettlementRequested || queue[0].NetLamports != 79995000 {
		t.Fatal(queue, err)
	}
	expire(queue[0].AcceptedQuoteId.Int64)
	replay, err := s.RequestSolPayout(ctx, admin, settlementFunds{}, legacy, next)
	if err != nil || !replay.RequestedAt.Time.Equal(queue[0].RequestedAt.Time) {
		t.Fatal("expired replay", replay, err)
	}
	last := requote(legacy, next)
	confirm(legacy, last)
	checkFunds("10.00")
	if _, err := s.ApproveSolSettlement(ctx, admin, good, legacy, last, "review final quote"); err != nil {
		t.Fatal(err)
	}
	queued, err := s.RequestSolPayout(ctx, admin, good, legacy, last)
	if err != nil {
		t.Fatal(err)
	}
	expire(queued.AcceptedQuoteId.Int64)
	checkFunds("10.00")
	if _, err = disabled.RejectSolSettlement(ctx, admin, legacy, bo.SettlementReview{QuoteIdx: last, ExpectedState: bo.SettlementRequested, Reason: "expired and unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RequestSolPayout(ctx, admin, good, legacy, last); err == nil {
		t.Fatal("revived a rejected request")
	}
	checkFunds("0.00")
}
