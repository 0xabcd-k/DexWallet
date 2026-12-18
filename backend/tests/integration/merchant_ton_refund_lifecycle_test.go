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

type tonRefundQuote int64

func (tonRefundQuote) SupportsMerchantTONPreview() bool { return true }
func (q tonRefundQuote) EstimateMerchantTONRefund(context.Context, int64, chainassets.DepositPreview) (chainassets.TONRefundEstimate, error) {
	return chainassets.TONRefundEstimate{Rate: decimal.NewFromInt(1000), Cap: decimal.New(int64(q), -9), ExpiresAt: time.Now().Add(time.Minute).UnixMilli()}, nil
}

func (f tonPaidFixture) application(t *testing.T, limit int64) bo.ApplyTONRefund {
	t.Helper()
	v, e := f.svc.PreviewMerchantTONRefund(f.ctx, tonRefundQuote(limit), "book")
	if e != nil || v.QuoteIdx == "" || v.PrincipalUSD != "10.00" || v.PrincipalTON != "0.01" {
		t.Fatal(v, e)
	}
	return tonRefundApplication(v)
}

func (f tonPaidFixture) check(t *testing.T, balance, hold string, completed int) {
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
	rows, err := s.TONRefunds(ctx, admin, 1)
	if err != nil || len(rows) != 1 || rows[0].State != bo.RefundPending || rows[0].PaymentHash == "" {
		t.Fatal("review queue", err)
	}
	f.approve(t, in)
	change, err := s.PreviewTONRefundFee(ctx, tonRefundQuote(575000), "book")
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
	raw, err := os.ReadFile("../../logic/chainreceipt/testdata/ton-merchant-refund.json")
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
			f := tonPaidOrder(t, "ton_rf_"+mode)
			payouts := f.payouts(t)
			s, ctx := f.svc, f.ctx
			mustExec(t, f.db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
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
			f.check(t, "12.50", "10.57", 0)
			if mode == "settled" {
				node.proof = archive.Evidence
				for range 2 {
					if err = advance(); err != nil || r.State != bo.RefundCompleted || r.MerchantNano != 556857 || r.ReceiveHash.String != "c7679e3c0c14c84ec8d400f42610d5d1d5e753d67dbe52d051713a613bfcb3ef" {
						t.Fatal("replay", r.State, err)
					}
				}
				f.check(t, "1.95", "0", 1)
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
			f.check(t, "12.50", "10.57", 0)
			if mode == "exhausted" {
				increase, err := s.PreviewTONRefundFee(ctx, tonRefundQuote(560000), "book")
				if err != nil || increase.AddedUSD != "0.56" || increase.BodyHash != a.BodyHash {
					t.Fatal("increase", increase, err)
				}
				if _, err = s.AuthorizeTONRefundFee(ctx, "book", increase.TONRefundFeeConsent); err != nil {
					t.Fatal(err)
				}
				f.check(t, "12.50", "11.13", 0)
			}
		})
	}
}

func TestMerchantTONRefundMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "ton_refund_down")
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
	if err = m.Migrate(106); err == nil || !strings.Contains(err.Error(), "ck_ton_refund_rollback") {
		t.Fatal("unprotected refund downgrade", err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_ton_refund WHERE state='pending' AND principal_nano=10000000 AND fee_cap_nano=556872").Scan(&count); err != nil || count != 1 {
		t.Fatal("lost refund", err)
	}
}
