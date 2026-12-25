//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func TestAdminMerchantSolCredit(t *testing.T) {
	for _, asset := range []string{chainassets.SolanaDevnetSOL, chainassets.SolanaDevnetUSDC, merchantTestUSDT} {
		for _, mode := range []string{"single", "split"} {
			t.Run(mode+"/"+asset, func(t *testing.T) {
				withMerchantSolFixture(t, false, false, asset, "_"+mode, func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
					f.checkMerchantCredit(t, ctx, mode == "split")
				})
			})
		}
	}
}

func (f merchantSolFixture) singleCreditOrder(t *testing.T, ctx context.Context) chainassets.DepositPreview {
	t.Helper()
	token := strings.Repeat("1", 32)
	mustExec(t, f.db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
 VALUES(1,'single','Shop','Book',0.03,15,'chain',?,'https://example.test','open',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, token)
	f.fundPayer(t)
	actor := user.Actor{UserID: 1, AuthVersion: 1}
	q, e := f.service.QuoteSol(ctx, f.chain, actor, token, base58.Encode(f.payer.Public().(ed25519.PublicKey)), f.asset, true)
	if e != nil {
		t.Fatal(e)
	}
	msg, e := base64.StdEncoding.DecodeString(q.SolMessage)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.service.AuthorizeSol(ctx, f.chain, actor, token, q.QuoteIdx, base58.Encode(ed25519.Sign(f.payer, msg)), q.SolFailureFeeCapUSD); e != nil {
		t.Fatal(e)
	}
	return q
}

func (f merchantSolFixture) checkMerchantCredit(t *testing.T, ctx context.Context, split bool) {
	t.Helper()
	s, db := f.service, f.db
	admin := reviewAdmin(t, db, s, f.ns)
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	var q chainassets.DepositPreview
	net, avail := "0.03", "1.00"
	if split {
		q = f.acceptCombined(t, ctx)
		net, avail = "0.02", "0.99"
	} else {
		q = f.singleCreditOrder(t, ctx)
	}
	checkReserved := func() {
		t.Helper()
		if split {
			checkCreditTotals(t, ctx, s, admin, "0.98", "0.02", "0.00")
		} else {
			checkCreditTotals(t, ctx, s, admin, "0.99", "0.01", "0.00")
		}
	}
	checkReserved()
	terms, e := q.MerchantSolPayment()
	if e != nil {
		t.Fatal(e)
	}
	node := &merchantTestNetwork{Service: f.chain}
	worker, e := deposit.NewSolExecution(sqlx.NewSqlConnFromDB(db), node, q.QuoteIdx, terms.Terms, f.sponsor)
	if e != nil {
		t.Fatal(e)
	}
	signed, e := worker.Step(ctx)
	if e != nil || !signed.TxSignature.Valid {
		t.Fatal(e)
	}
	target := bo.ReviewTarget{OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx}
	load := func() bo.PaymentReview {
		t.Helper()
		v, e := s.AdminPaymentReview(ctx, admin, target)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	initial := load()
	if initial.SolCreditState != "" {
		t.Fatal("unresolved payment offered for credit")
	}
	req := bo.MerchantSolCreditRequest{OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx, MerchantIdx: initial.MerchantIdx, UserIdx: initial.UserIdx, AmountUSD: "0.03", BalanceUSD: q.CombinedBalanceUSD, Signature: signed.TxSignature.String, Reason: "checked original transaction"}
	reject := func(in bo.MerchantSolCreditRequest) {
		t.Helper()
		if _, err := s.CreditMerchantSol(ctx, admin, in); err == nil {
			t.Fatal("unsafe credit", in)
		}
	}
	reject(req)
	if _, e = worker.Step(ctx); !errors.Is(e, errLostDevnetAck) {
		t.Fatal("missing dropped broadcast acknowledgement", e)
	}
	final, e := worker.Step(ctx)
	if e != nil || final.ExecutionState != deposit.SolFinalized {
		t.Fatal("missing finalized observation", e)
	}
	_, queue, e := s.AdminWorkbench(ctx, admin, bo.WorkPayment, bo.WorkOldest, 1)
	if e != nil || len(queue) != 1 || queue[0].Idx != q.MerchantOrderIdx || queue[0].QuoteIdx != q.QuoteIdx || queue[0].State != bo.WorkCreditReview {
		t.Fatal("missing finalized payment in operations inbox", queue, e)
	}
	v := load()
	if v.SolCreditState != bo.MerchantCreditReady || v.ChainUSD != net || v.NetworkFeeSol != "0.00001" || v.FinalizedSlot != 123 || v.Signature != req.Signature || v.ReviewSource != 0 {
		t.Fatal("incorrect payment review", v.SolCreditState, v.ChainUSD, v.NetworkFeeSol, v.FinalizedSlot)
	}
	if _, err := s.CreditMerchantSol(ctx, bo.Actor{Realm: bo.Merchant, ID: 1}, req); err == nil {
		t.Fatal("merchant credited its own order")
	}
	for _, change := range []func(*bo.MerchantSolCreditRequest){
		func(r *bo.MerchantSolCreditRequest) { r.AmountUSD = "0.04" },
		func(r *bo.MerchantSolCreditRequest) { r.BalanceUSD = "0.02" },
		func(r *bo.MerchantSolCreditRequest) { r.MerchantIdx += "1" },
		func(r *bo.MerchantSolCreditRequest) { r.UserIdx += "1" },
		func(r *bo.MerchantSolCreditRequest) { r.Revision++ },
		func(r *bo.MerchantSolCreditRequest) { r.QuoteIdx = strings.Repeat("b", 32) },
		func(r *bo.MerchantSolCreditRequest) { r.Signature = signed.UserSignature },
		func(r *bo.MerchantSolCreditRequest) { r.Reason = " " },
	} {
		bad := req
		change(&bad)
		reject(bad)
	}
	mustExec(t, db, "UPDATE sol_deposit_order SET tx_signature=user_signature")
	if load().SolCreditState != bo.MerchantCreditBlocked {
		t.Fatal("false sponsor signature accepted")
	}
	bad := req
	bad.Signature = signed.UserSignature
	reject(bad)
	mustExec(t, db, "UPDATE sol_deposit_order SET tx_signature=?", req.Signature)
	if split {
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET principal_hold_id=failure_hold_id")
		if load().SolCreditState != bo.MerchantCreditBlocked {
			t.Fatal("wrong hold accepted")
		}
		reject(req)
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET principal_hold_id=(SELECT id FROM account_hold WHERE business_type='combined_sol_principal')")
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit ADD CONSTRAINT test_shop_credit CHECK(action<>'credit_merchant_sol' OR result<>'success')")
	if _, e = s.CreditMerchantSol(ctx, admin, req); e == nil || !strings.Contains(e.Error(), "test_shop_credit") {
		t.Fatal("expected audit failure", e)
	}
	mustExec(t, db, "ALTER TABLE backoffice_audit DROP CHECK test_shop_credit")
	var ok bool
	if e = db.QueryRow(`SELECT (SELECT COUNT(*) FROM merchant_payable)=0 AND (SELECT COUNT(*) FROM merchant_delivery)=0
		AND (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_paid')=0 AND NOT EXISTS(SELECT 1 FROM account_hold WHERE status<>'held')`).Scan(&ok); e != nil || !ok || load().SolCreditState != bo.MerchantCreditReady {
		t.Fatal("partial posting", e)
	}
	checkReserved()
	start := make(chan struct{})
	done := make(chan error, 3)
	for range 2 {
		go func() { <-start; _, e := s.CreditMerchantSol(ctx, admin, req); done <- e }()
	}
	if split {
		go func() {
			<-start
			done <- deposit.SettleMerchantSol(ctx, f.tx, f.ledger, q.QuoteIdx, q.MerchantOrderIdx)
		}()
	} else {
		done <- nil
	}
	close(start)
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	first, e := s.CreditMerchantSol(ctx, admin, req)
	if e != nil || first.VoucherIdx == "" || first.AmountUSD != "0.03" || first.CreditedAt <= 0 {
		t.Fatal("missing original receipt", first, e)
	}
	if retry, err := s.CreditMerchantSol(ctx, admin, req); err != nil || retry != first {
		t.Fatal("changed payment receipt", err)
	}
	if _, err := s.AdminPaymentReview(ctx, admin, target); err == nil {
		t.Fatal("paid order still in queue")
	}
	if _, err := deposit.CreditSol(ctx, f.tx, f.ledger, q.QuoteIdx, s.UserIdx.Encode); err == nil {
		t.Fatal("credited a personal deposit")
	}
	if _, queue, err := s.AdminWorkbench(ctx, admin, bo.WorkPayment, bo.WorkOldest, 1); err != nil || len(queue) != 0 {
		t.Fatal("settled payment remained in operations inbox", queue, err)
	}
	checkCreditTotals(t, ctx, s, admin, avail, "0.00", "0.03")
	report, err := s.AdminChainUSD(ctx, admin, bo.ChainUSDMerchant, 1)
	if err != nil || report.Payments != 1 || report.Deposits != 0 || report.IssueCount != 0 || len(report.Items) != 1 {
		t.Fatal("merchant reconciliation", err, report)
	}
	wantBalance := "0.00"
	if split {
		wantBalance = "0.01"
	}
	if l := report.Items[0]; l.ChainUSD != net || l.BalanceUSD != wantBalance || l.ExpectedUSD != "0.03" || l.PostedUSD != "0.03" || l.OrderIdx != q.MerchantOrderIdx || l.MerchantIdx != req.MerchantIdx || l.VoucherIdx != first.VoucherIdx {
		t.Fatal("incorrect merchant credit", l, wantBalance)
	}
	line := checkCreditEvidence(t, ctx, s, admin, bo.ReconcilePayable, req.MerchantIdx, first.VoucherIdx, first.AmountUSD)
	if line.OrderNo != v.OrderNo {
		t.Fatal("merchant credit not linked to original order", line.OrderNo, v.OrderNo)
	}
	var audits int
	if e = db.QueryRow(`SELECT (SELECT count(*) FROM backoffice_audit WHERE action='credit_merchant_sol' AND result='success'),
		(SELECT balance_usd FROM merchant_payable WHERE merchant_id=1)=0.03 AND (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.sol_paid')=1
		AND (SELECT COUNT(*) FROM merchant_delivery WHERE amount_usd=0.03)=1 AND (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='payment' AND action='post')=1
		AND (SELECT balance=? AND held_balance=0 FROM user_account WHERE kind='usd_balance' AND user_id=1)`, avail).Scan(&audits, &ok); e != nil || !ok || audits > 1 || !split && audits != 1 {
		t.Fatal("wrong settlement, fee, delivery or audit count", audits, ok, e)
	}
	if split {
		mustExec(t, db, "UPDATE merchant_combined_sol_quote SET principal_hold_id=failure_hold_id")
		report, e = s.AdminChainUSD(ctx, admin, bo.ReceiptIssues, 1)
		if e != nil || len(report.Items) != 1 || !slices.Contains(report.Items[0].Issues, bo.CreditBalanceMismatch) {
			t.Fatal("missing combined principal", report, e)
		}
	}
}
