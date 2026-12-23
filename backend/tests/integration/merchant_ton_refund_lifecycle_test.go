//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

type tonFeeFixture struct {
	tonRefundQuote
	testTONUSDTRefundEstimate
}

type tonRefundQuote int64

func (tonRefundQuote) SupportsMerchantTONPreview() bool { return true }
func (q tonRefundQuote) EstimateMerchantTONRefund(context.Context, int64, chainassets.DepositPreview) (chainassets.TONRefundEstimate, error) {
	return chainassets.TONRefundEstimate{Rate: decimal.NewFromInt(1000), Cap: decimal.New(int64(q), -9), ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}, nil
}

func (f tonPaidFixture) application(t *testing.T, limit int64) bo.ApplyTONRefund {
	t.Helper()
	v, e := f.svc.PreviewMerchantTONRefund(f.ctx, tonRefundQuote(limit), "book")
	usd, ton := "10.00", "0.01"
	if f.q.CombinedBalanceUSD != "" {
		usd, ton = "7.60", "0.0076"
	}
	if e != nil || v.QuoteIdx == "" || v.BalanceUSD != f.q.CombinedBalanceUSD || v.PrincipalUSD != usd || v.PrincipalTON != ton {
		t.Fatal(v, e)
	}
	return tonRefundApplication(v)
}

func (f tonPaidFixture) check(t *testing.T, balance, hold string, completed int) {
	t.Helper()
	checkRefundStatement(t, f.ctx, f.svc, hold, completed)
	f.checkTONAccounting(t, balance, hold, completed)
}

func (f tonPaidFixture) checkTONAccounting(t *testing.T, balance, hold string, completed int) {
	t.Helper()
	var ok bool
	err := f.db.QueryRow(`SELECT balance_usd=? AND refund_held_usd=? AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_ton_refund')=? AND
 (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.ton_refunded' AND version=2)=? AND
 (SELECT COUNT(*) FROM merchant_delivery WHERE ton_refund_id IS NOT NULL AND event_version=2)=?
 FROM merchant_payable WHERE merchant_id=1`, balance, hold, completed, completed, completed).Scan(&ok)
	if err != nil || !ok {
		t.Fatal("unexpected merchant balance, holds, vouchers or notification", balance, hold, completed, err)
	}
}

func TestMerchantTONRefundReview(t *testing.T) {
	f := tonPaidOrder(t, "ton_refund_review")
	s, ctx := f.svc, f.ctx
	v, err := f.disabled.PreviewMerchantTONRefund(ctx, tonRefundQuote(550000), "book")
	if err != nil || v.QuoteIdx != "" || v.ExecutionEnabled {
		t.Fatal("expected estimate only", v, err)
	}
	in := f.application(t, 550000)
	if _, err = f.disabled.ApplyTONRefund(ctx, in); err == nil {
		t.Fatal("disabled service accepted new request")
	}
	mustExec(t, f.db, "UPDATE merchant_ton_refund SET expires_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND")
	if _, err = s.ApplyTONRefund(ctx, in); err == nil {
		t.Fatal("expired quote")
	}
	f.check(t, "12.50", "0", 0)
	in = f.application(t, 550000)
	stale := f.application(t, 550000)
	wrong := in
	wrong.FeeBudgetUSD = "0.54"
	if _, err = s.ApplyTONRefund(ctx, wrong); err == nil {
		t.Fatal("altered terms accepted")
	}
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=10.54")
	if _, err = s.ApplyTONRefund(ctx, in); err == nil {
		t.Fatal("insufficient reservation")
	}
	f.check(t, "10.54", "0", 0)
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=12.50")
	replies := make(chan error, 2)
	for range 2 {
		go func() { _, err := s.ApplyTONRefund(ctx, in); replies <- err }()
	}
	for range 2 {
		if err = <-replies; err != nil {
			t.Fatal(err)
		}
	}
	f.check(t, "12.50", "10.55", 0)
	if _, err = s.ApplyTONRefund(ctx, stale); err == nil {
		t.Fatal("competing request accepted")
	}
	admin := bo.Actor{Realm: bo.Super}
	rows, err := s.TONRefunds(ctx, admin, bo.QueuePage{Page: 1})
	if err != nil || len(rows) != 1 || rows[0].State != bo.RefundPending || rows[0].PaymentHash == "" {
		t.Fatal("review queue", err)
	}
	f.approve(t, in)
	change, err := s.PreviewTONRefundFee(ctx, tonFeeFixture{tonRefundQuote: 575000}, "book")
	if err != nil || change.QuoteIdx == "" || change.AddedUSD != "0.02" || change.BodyHash != "" {
		t.Fatal(change, err)
	}
	bad := change.TONRefundFeeConsent
	bad.AddedUSD = "0.01"
	if _, err = s.AuthorizeTONRefundFee(ctx, "book", bad); err == nil {
		t.Fatal("changed increase")
	}
	for range 2 {
		if _, err = s.AuthorizeTONRefundFee(ctx, "book", change.TONRefundFeeConsent); err != nil {
			t.Fatal(err)
		}
	}
	f.check(t, "12.50", "10.57", 0)
	revoke := bo.ReviewTONRefund{PaymentIdx: in.PaymentIdx, RefundIdx: in.QuoteIdx, ExpectedState: bo.TONRefundApproved, Decision: bo.RejectRefund, Reason: "cancel before signing"}
	for range 2 {
		if _, err = s.ReviewTONRefund(ctx, admin, revoke); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.ApplyTONRefund(ctx, stale); err == nil {
		t.Fatal("reused quote after rejection")
	}
	f.check(t, "12.50", "0", 0)
	f.approve(t, f.application(t, 550000))
	f.check(t, "12.50", "10.55", 0)
}

type archivedTONRefund struct {
	bo.TONRefundNode
	proof chainassets.TONEvidence
}

func (n archivedTONRefund) ReadTONSendEvidence(context.Context, string, string) (chainassets.TONEvidence, error) {
	return n.proof, nil
}

func TestMerchantTONRefundRecovery(t *testing.T) {
	testTONRefundRecovery(t, false)
}

func TestMerchantCombinedTONRefundRecovery(t *testing.T) {
	testTONRefundRecovery(t, true)
}

func testTONRefundRecovery(t *testing.T, combined bool) {
	t.Helper()
	file, label := "ton-merchant-refund", "ton_rf_"
	held, increased, finalBalance := "10.57", "11.13", "1.95"
	feeNano, receipt := int64(556857), "c7679e3c0c14c84ec8d400f42610d5d1d5e753d67dbe52d051713a613bfcb3ef"
	if combined {
		file, label = "ton-combined-refund", "ton_combo_"
		held, increased, finalBalance = "11.17", "11.73", "1.35"
		feeNano, receipt = 553234, "9a9120550159ed81bb63f7d4a09c0d11e423b27e396100afae93bdb73a758202"
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var archive tonRefundArchive
	if err = json.Unmarshal(raw, &archive); err != nil {
		t.Fatal(err)
	}
	a := archive.Attempt
	for _, mode := range []string{"settled", "ordinary", "platform", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			var f tonPaidFixture
			if combined {
				f = combinedTONOrder(t, label+mode)
			} else {
				f = tonPaidOrder(t, label+mode)
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
			}
			payouts := f.payouts(t)
			s, ctx := f.svc, f.ctx
			in := f.application(t, 570000)
			f.approve(t, in)
			r, err := payouts.FindTONRefund(ctx, in.QuoteIdx)
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, f.db, `INSERT INTO merchant_ton_refund_attempt(body_hash,refund_id,sender,seqno,valid_until,sent_nano,budget_nano,platform_signature,broadcast_at)
 VALUES(?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6))`, a.BodyHash, r.Id, a.Sender, a.Seqno, a.ValidUntil, a.SentNano, r.FeeCapNano, a.PlatformSignature)
			mustExec(t, f.db, "UPDATE merchant_ton_refund SET body_hash=?,state='paying' WHERE id=?", a.BodyHash, r.Id)
			cancel := bo.ReviewTONRefund{PaymentIdx: in.PaymentIdx, RefundIdx: in.QuoteIdx, ExpectedState: bo.TONRefundApproved, Decision: bo.RejectRefund, Reason: "late rejection"}
			if _, err = s.ReviewTONRefund(ctx, bo.Actor{Realm: bo.Super}, cancel); err == nil {
				t.Fatal("cancelled signed refund")
			}
			node := archivedTONRefund{proof: archive.Evidence}
			node.proof.Transaction = nil
			advance := func() error {
				var e error
				r, e = payouts.AdvanceTONRefund(ctx, node, in.QuoteIdx, a.BodyHash, false)
				return e
			}
			if _, err = payouts.AdvanceTONRefund(ctx, node, in.QuoteIdx, f.dispatchHash, true); err == nil {
				t.Fatal("accepted payment hash for refund")
			}
			if _, err = payouts.AdvanceTONRefund(ctx, archivedTONRefund{proof: chainassets.TONEvidence{Parent: json.RawMessage(`{"transactions":[]}`)}}, in.QuoteIdx, a.BodyHash, false); err == nil {
				t.Fatal("settled without a trace")
			}
			if _, err = payouts.SignTONRefund(ctx, node, in.QuoteIdx, a.BodyHash, nil, bo.TONRefundLimit{Sender: r.Sender, Recipient: r.Recipient, PrincipalNano: r.PrincipalNano, MaxFeeNano: r.FeeCapNano}); err == nil {
				t.Fatal("re-signed unresolved refund")
			}
			if advance() == nil {
				t.Fatal("settled from sender alone")
			}
			f.check(t, "12.50", held, 0)
			if combined {
				f.checkCombinedTONCredit(t, false)
			}
			if mode == "settled" {
				node.proof = archive.Evidence
				if combined {
					f.checkTONRefundRollback(t, label+mode, held, advance)
					payouts = f.payouts(t)
					f.settleBehindBalancePayment(t, advance)
				}
				for range 2 {
					if err = advance(); err != nil || r.State != bo.RefundCompleted || r.MerchantNano != feeNano || r.ReceiveHash.String != receipt {
						t.Fatal("replay", r.State, err)
					}
				}
				if combined {
					if _, err = f.disabled.ApplyTONRefund(ctx, in); err != nil {
						t.Fatal("replay with new requests disabled", err)
					}
					f.checkCombinedTONCredit(t, true)
				}
				f.check(t, finalBalance, "0", 1)
				return
			}
			// Model a skipped W5 action using the signed message and the original receipt verifier.
			p := chainassets.TONMerchantReturn{Seqno: uint32(a.Seqno), ValidUntil: uint32(a.ValidUntil), SentNano: a.SentNano}
			_, _, wire, e := p.Signed(f.q, nil, a.PlatformSignature)
			if e != nil {
				t.Fatal(e)
			}
			failed := changeTestNode{plan: p}
			if e = failed.SubmitTON(ctx, chainassets.TONTestnet, wire); e != nil {
				t.Fatal(e)
			}
			fee := int64(250000)
			if mode == "exhausted" {
				fee = 800000
			}
			node.proof = failed.receipt(t, f.q, true, fee, mode == "platform")
			if err = advance(); err != nil || r.State != bo.TONRefundFeeReview {
				t.Fatal("skipped", r.State, err)
			}
			d := bo.TONRefundDecision{Bearer: bo.TONFeeMerchant, Operator: "test", Reason: "verified skipped action"}
			if mode == "platform" {
				if _, err = payouts.AssessTONRefund(ctx, in.QuoteIdx, a.BodyHash, d); err == nil {
					t.Fatal("passed platform shortfall to merchant")
				}
				d.Bearer = bo.TONFeePlatform
			}
			for range 2 {
				if r, err = payouts.AssessTONRefund(ctx, in.QuoteIdx, a.BodyHash, d); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "platform" && r.MerchantNano != 0 || mode == "ordinary" && (r.MerchantNano <= 0 || r.MerchantNano > fee) || mode == "exhausted" && (r.MerchantNano != r.FeeCapNano || r.State != bo.TONRefundExhausted) {
				t.Fatal("fee responsibility", r.State, r.MerchantNano)
			}
			f.check(t, "12.50", held, 0)
			if combined {
				f.checkCombinedTONCredit(t, false)
			}
			if mode == "exhausted" {
				increase, err := s.PreviewTONRefundFee(ctx, tonFeeFixture{tonRefundQuote: 560000}, "book")
				if err != nil || increase.AddedUSD != "0.56" || increase.BodyHash != a.BodyHash {
					t.Fatal("increase", increase, err)
				}
				if _, err = s.AuthorizeTONRefundFee(ctx, "book", increase.TONRefundFeeConsent); err != nil {
					t.Fatal(err)
				}
				f.check(t, "12.50", increased, 0)
				if combined {
					f.checkCombinedTONCredit(t, false)
				}
			}
		})
	}
}

func TestMerchantTONRefundMigration(t *testing.T) {
	testTONRefundDowngrade(t, false)
}
func TestMerchantTONUSDTRefundMigration(t *testing.T) {
	testTONRefundDowngrade(t, true)
}
func testTONRefundDowngrade(t *testing.T, token bool) {
	t.Helper()
	nameSuffix := "ton_refund_down"
	if token {
		nameSuffix = "ton_token_down"
	}
	name, dsn, db, err := testRun.NewDatabase(context.Background(), nameSuffix)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(107); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'book','Shop','Book',12.50,15,'chain',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("b", 32))
	const pending = `INSERT INTO merchant_ton_refund(order_id,previous_id,active_order_id,state,payment_hash,sender,recipient,
 principal_nano,usd_per_ton,principal_usd,original_cap_nano,fee_cap_nano,fee_cap_usd,expires_at,reason,submitted_at)
 VALUES(1,0,1,'pending','hash','platform','payer',10000000,'1000',10.00,556872,556872,0.55,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE,'requested',UTC_TIMESTAMP(6))`
	mustExec(t, db, pending)
	if _, err = db.Exec(pending); err == nil || !strings.Contains(err.Error(), "uk_ton_refund_active") {
		t.Fatal("duplicate active refund", err)
	}
	if err = m.Migrate(108); err != nil {
		t.Fatal(err)
	}
	if token {
		mustExec(t, db, `INSERT INTO merchant_ton_refund(order_id,previous_id,state,payment_hash,sender,recipient,principal_nano,principal_usdt_atoms,usd_per_usdt,usd_per_ton,principal_usd,original_cap_nano,fee_cap_nano,fee_cap_usd,expires_at)
 VALUES(1,0,'quoted','second','platform','payer',0,2000000,'1.02','1000',2.04,3000000,3000000,3,UTC_TIMESTAMP(6)+INTERVAL 1 MINUTE)`)
		if err = m.Migrate(107); err == nil || !strings.Contains(err.Error(), "ck_ton_usdt_refund_rollback") {
			t.Fatal("lost token refund", err)
		}
		return
	}
	if err = m.Migrate(107); err != nil {
		t.Fatal(err)
	}
	if err = m.Migrate(106); err == nil || !strings.Contains(err.Error(), "ck_ton_refund_rollback") {
		t.Fatal("unprotected refund downgrade", err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_ton_refund WHERE state='pending' AND principal_nano=10000000 AND fee_cap_nano=556872").Scan(&count); err != nil || count != 1 {
		t.Fatal("lost refund", err)
	}
}

func (n archivedTONRefund) ReadTONJettonWithdrawalEvidence(context.Context, string, string) (chainassets.TONEvidence, error) {
	return n.proof, nil
}

func tokenRefundQuote(gas, funding int64) tonFeeFixture {
	return tonFeeFixture{testTONUSDTRefundEstimate: testTONUSDTRefundEstimate{chainassets.TONUSDTRefundEstimate{
		USDPerTON: decimal.NewFromInt(1000), USDPerUSDT: decimal.New(102, -2), NetworkFee: decimal.New(2888825, -9), NetworkCap: decimal.New(gas, -9), FundingCap: decimal.New(funding, -9), AccountFunding: decimal.New(funding, -9), ExpiresAt: time.Now().Add(time.Minute).UnixMilli(),
	}}}
}

func TestMerchantTONUSDTRefundAuthorization(t *testing.T) {
	f := creditedTONOrder(t, "ton_usdt_authorize", chainassets.TONDepositTestUSDT, true)
	ctx, s := f.ctx, f.svc
	over, err := s.PreviewMerchantTONUSDTRefund(ctx, tokenRefundQuote(10470000, 0), "book")
	if err != nil || over.QuoteIdx != "" || over.MaxShortfallUSD != "0.01" || over.ShortfallUSD != "0.00" {
		t.Fatal(over, err)
	}
	v, err := s.PreviewMerchantTONUSDTRefund(ctx, tokenRefundQuote(2888837, 0), "book")
	if err != nil || v.MaxDebitUSD != "4.92" || v.QuoteIdx == "" {
		t.Fatal(v, err)
	}
	in := tonUSDTRefundApplication(v)
	if _, err = f.disabled.ApplyTONRefund(ctx, in); err == nil {
		t.Fatal("application with USDT disabled")
	}
	for _, modify := range []func(*bo.ApplyTONRefund){
		func(i *bo.ApplyTONRefund) { i.PrincipalUSDT = v.PaidUSDT },
		func(i *bo.ApplyTONRefund) { i.FundingCapTON = "0.000001" },
		func(i *bo.ApplyTONRefund) { i.RefundUSDPerUSDT = "1" },
		func(i *bo.ApplyTONRefund) { i.PrincipalTON = v.PrincipalUSDT },
	} {
		invalid := in
		modify(&invalid)
		if _, err = s.ApplyTONRefund(ctx, invalid); err == nil {
			t.Fatal("changed terms accepted")
		}
	}
	f.check(t, "12.50", "0", 0)
	f.approve(t, in)
	f.check(t, "12.50", "4.92", 0)
	// Only funding rose. Gas still has its own limit, and the two values
	// are rounded once using the original rate, never the new market quote.
	next := tokenRefundQuote(2888837, 105340)
	next.USDPerTON = decimal.NewFromInt(2000)
	next.USDPerUSDT = decimal.NewFromInt(2)
	q, err := s.PreviewTONRefundFee(ctx, next, "book")
	if err != nil || q.QuoteIdx == "" || q.AddedTON != "0" || q.AddedFundingTON != "0.00010534" || q.AddedUSD != "0.11" || q.FeeCapUSD != "2.99" {
		t.Fatal(q, err)
	}
	stale, err := s.PreviewTONRefundFee(ctx, tokenRefundQuote(3000000, 0), "book")
	if err != nil {
		t.Fatal(err)
	}
	invalid := q.TONRefundFeeConsent
	invalid.AddedFundingTON = "0"
	if _, err = s.AuthorizeTONRefundFee(ctx, "book", invalid); err == nil {
		t.Fatal("tampered funding increase")
	}
	for range 2 {
		if _, err = s.AuthorizeTONRefundFee(ctx, "book", q.TONRefundFeeConsent); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.AuthorizeTONRefundFee(ctx, "book", stale.TONRefundFeeConsent); err == nil {
		t.Fatal("stale limits overwrote funding increase")
	}
	f.check(t, "12.50", "5.03", 0)
	q, err = s.PreviewTONRefundFee(ctx, tokenRefundQuote(2888838, 0), "book")
	if err != nil || q.QuoteIdx == "" || q.AddedFundingTON != "0" || q.FundingCapTON != "0.00010534" || q.AddedTON != "0.000000001" || q.AddedUSD != "0.00" {
		t.Fatal(q, err)
	}
	if _, err = s.AuthorizeTONRefundFee(ctx, "book", q.TONRefundFeeConsent); err != nil {
		t.Fatal(err)
	}
	f.check(t, "12.50", "5.03", 0)
}

// A payment already holding the payer's USD account must be able to credit the
// merchant while the refund waits for that same account. NOWAIT makes a lock
// inversion observable without relying on which transaction MySQL would abort.
func (f tonPaidFixture) settleBehindBalancePayment(t *testing.T, advance func() error) {
	t.Helper()
	payment, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer payment.Rollback()
	var id int64
	if err = payment.QueryRow("SELECT id FROM user_account WHERE user_id=1 AND kind='usd_balance' FOR UPDATE").Scan(&id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- advance() }()
	// Synchronize on the waiting credit in this isolated database, not a sleep.
	deadline := time.Now().Add(4 * time.Second)
	for {
		var waiting bool
		err = payment.QueryRow(`SELECT EXISTS(SELECT 1 FROM information_schema.PROCESSLIST
 WHERE DB=DATABASE() AND ID<>CONNECTION_ID()
 AND (INFO LIKE 'INSERT INTO user_account%' OR INFO LIKE '%FROM user_account%FOR UPDATE%'))`).Scan(&waiting)
		if err != nil || waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Error("refund did not reach the payer account")
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err == nil {
		err = payment.QueryRow("SELECT merchant_id FROM merchant_payable WHERE merchant_id=1 FOR UPDATE NOWAIT").Scan(&id)
	}
	if err != nil {
		t.Error("payment could not lock merchant payable while refund waited", err)
	}
	if err = payment.Rollback(); err != nil {
		t.Error(err)
	}
	if err = <-done; err != nil {
		t.Fatal("refund after account release", err)
	}
}

func (f tonPaidFixture) checkTONRefundRollback(t *testing.T, name, held string, advance func() error) {
	t.Helper()
	mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=?-0.01 WHERE merchant_id=1", held)
	if err := advance(); err == nil {
		t.Fatal("settled without the full reservation")
	}
	// The injected shortfall changes the payable row only. The original
	// authorization still backs the full statement and reconciliation amount.
	short := decimal.RequireFromString(held).Sub(decimal.New(1, -2)).StringFixed(2)
	f.checkTONAccounting(t, "12.50", short, 0)
	checkRefundStatement(t, f.ctx, f.svc, held, 0)
	admin := reviewAdmin(t, f.db, f.svc, testRun.Name("redis", name))
	checkDifference := func(want int) {
		t.Helper()
		_, issues, err := f.svc.AdminReconciliation(f.ctx, admin, bo.ReconcileMerchant, 1)
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, issue := range issues {
			if issue.Kind != bo.ReconcileRefundHeld {
				continue
			}
			found++
			if issue.Recorded.StringFixed(2) != short || issue.Expected.StringFixed(2) != held {
				t.Fatal("wrong refund hold difference", issue)
			}
			rows, more, err := f.svc.AdminReconciliationEvidence(f.ctx, admin, issue.Kind, issue.Idx, 1)
			if err != nil || more || len(rows) != 1 || rows[0].OrderNo != "book" || rows[0].Amount.StringFixed(2) != held {
				t.Fatal("missing original TON refund reservation", rows, err)
			}
		}
		if found != want {
			t.Fatal("unexpected refund hold discrepancy count", found, issues)
		}
	}
	checkDifference(1)
	f.checkCombinedTONCredit(t, false)
	mustExec(t, f.db, "UPDATE merchant_payable SET refund_held_usd=? WHERE merchant_id=1", held)
	mustExec(t, f.db, "ALTER TABLE event_outbox ADD CONSTRAINT reject_ton_refund CHECK (kind<>'merchant.ton_refunded')")
	if err := advance(); err == nil || !strings.Contains(err.Error(), "reject_ton_refund") {
		t.Fatal("missing rollback", err)
	}
	f.check(t, "12.50", held, 0)
	checkDifference(0)
	f.checkCombinedTONCredit(t, false)
	mustExec(t, f.db, "ALTER TABLE event_outbox DROP CHECK reject_ton_refund")
}

func TestMerchantTONUSDTRefundRecovery(t *testing.T) {
	testTONUSDTRefundRecovery(t, false)
}

func TestMerchantCombinedTONUSDTRefundRecovery(t *testing.T) {
	testTONUSDTRefundRecovery(t, true)
}

func testTONUSDTRefundRecovery(t *testing.T, combined bool) {
	t.Helper()
	file, label := "ton-merchant-usdt-refund", "ton_token_"
	held, finalBalance := "5.14", "7.58"
	feeNano, receipt := int64(2888825), "3bf8d6d79f83b7eea556d1df6409db34eea8e243b076ef1722eea865ec28b7cd"
	if combined {
		file, label = "ton-combined-usdt-refund", "mix_token_"
		held, finalBalance = "5.89", "6.61"
		feeNano, receipt = 2884615, "6459cd4b1d3b5c4a5bc1865bedb91896d036cc047fec4ec72280934fb4bcbddd"
	}
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var archive tonRefundArchive
	if err = json.Unmarshal(raw, &archive); err != nil {
		t.Fatal(err)
	}
	a := archive.Attempt
	for _, mode := range []string{"settled", "platform", "ordinary"} {
		t.Run(mode, func(t *testing.T) {
			var f tonPaidFixture
			if combined {
				f = combinedTONUSDTOrder(t, label+mode)
			} else {
				f = creditedTONOrder(t, label+mode, chainassets.TONDepositTestUSDT, true)
				mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
			}
			ctx, payouts := f.ctx, f.payouts(t)
			quote := tokenRefundQuote(3000000, 105340)
			if combined {
				// Replay the actual authorized caps and network estimate from the signed refund.
				quote = tokenRefundQuote(a.BudgetNano, a.FundingBudgetNano)
				quote.NetworkFee = decimal.New(2884614, -9)
			}
			v, err := f.svc.PreviewMerchantTONUSDTRefund(ctx, quote, "book")
			if err != nil {
				t.Fatal(err)
			}
			f.approve(t, tonUSDTRefundApplication(v))
			r, err := payouts.FindTONRefund(ctx, v.QuoteIdx)
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, f.db, `INSERT INTO merchant_ton_refund_attempt(body_hash,refund_id,sender,seqno,valid_until,sent_nano,budget_nano,jetton_atoms,funding_budget_nano,platform_signature,broadcast_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(6))`, a.BodyHash, r.Id, a.Sender, a.Seqno, a.ValidUntil, a.SentNano, r.FeeCapNano, a.JettonAtoms, r.FundingCapNano, a.PlatformSignature)
			mustExec(t, f.db, "UPDATE merchant_ton_refund SET body_hash=?,state='paying' WHERE id=?", a.BodyHash, r.Id)
			node := archivedTONRefund{proof: archive.Evidence}
			node.proof.Trace = nil
			advance := func() error {
				var e error
				r, e = payouts.AdvanceTONRefund(ctx, node, v.QuoteIdx, a.BodyHash, false)
				return e
			}
			if advance() == nil {
				t.Fatal("settled without complete Jetton proof")
			}
			f.check(t, "12.50", held, 0)
			if combined {
				f.checkCombinedTONCredit(t, false)
			}
			if mode == "settled" {
				node.proof = archive.Evidence
				if combined {
					f.checkTONRefundRollback(t, label+mode, held, advance)
					payouts = f.payouts(t)
					f.settleBehindBalancePayment(t, advance)
				}
				for range 2 {
					if err = advance(); err != nil || r.State != bo.RefundCompleted || r.MerchantNano != feeNano || r.FundingNano != 0 || r.ReceiveHash.String != receipt {
						t.Fatal("USDT replay", r.State, err)
					}
				}
				if combined {
					if _, err = f.disabled.ApplyTONRefund(ctx, tonUSDTRefundApplication(v)); err != nil {
						t.Fatal("closed route replay", err)
					}
					f.checkCombinedTONCredit(t, true)
				}
				f.check(t, finalBalance, "0", 1)
				return
			}
			p := chainassets.TONMerchantReturn{FullUSDTRefund: true, JettonAtoms: a.JettonAtoms, Seqno: uint32(a.Seqno), ValidUntil: uint32(a.ValidUntil), SentNano: a.SentNano}
			_, _, wire, err := p.Signed(f.q, nil, a.PlatformSignature)
			if err != nil {
				t.Fatal(err)
			}
			failed := changeTestNode{plan: p}
			if err = failed.SubmitTON(ctx, chainassets.TONTestnet, wire); err != nil {
				t.Fatal(err)
			}
			node.proof = failed.receipt(t, f.q, true, 310000, mode == "platform")
			node.proof.Dispatch, node.proof.Parent = node.proof.Parent, nil
			if err = advance(); err != nil || r.State != bo.TONRefundFeeReview {
				t.Fatal("skipped USDT transfer", r.State, err)
			}
			d := bo.TONRefundDecision{Bearer: bo.TONFeeMerchant, Operator: "test", Reason: "verified skipped W5 action"}
			expected := int64(309990)
			if mode == "platform" {
				if _, err = payouts.AssessTONRefund(ctx, v.QuoteIdx, a.BodyHash, d); err == nil {
					t.Fatal("charged platform shortage to merchant")
				}
				d.Bearer = bo.TONFeePlatform
				expected = 0
			}
			for range 2 {
				if r, err = payouts.AssessTONRefund(ctx, v.QuoteIdx, a.BodyHash, d); err != nil || r.MerchantNano != expected || r.FundingNano != 0 || r.State != bo.TONRefundRetryReady {
					t.Fatal("responsibility", r.State, r.MerchantNano, err)
				}
			}
			f.check(t, "12.50", held, 0)
			if combined {
				f.checkCombinedTONCredit(t, false)
			}
		})
	}
}
