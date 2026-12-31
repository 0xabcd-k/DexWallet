//go:build integration

package server

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	userlogic "github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkMerchantBalance(t *testing.T, s *shared.ServiceContext, admin, merchant string, call orderHTTPCall, sink *webhookSink) {
	t.Helper()
	ctx := context.Background()
	const checkout = "/v1/user/merchant-checkout"
	const pay = checkout + "/pay-balance"
	var actors [2]userlogic.Actor
	var tokens [2]string
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i, email := range []string{"order-payer-a@example.com", "order-payer-b@example.com"} {
		user, err := s.Users.ResolveOrCreateVerifiedEmail(ctx, normalizedEmail(t, email))
		if err != nil {
			t.Fatal(err)
		}
		actors[i] = userlogic.Actor{UserID: user.User.Id, AuthVersion: user.User.AuthVersion}
		tokens[i], _, err = s.Tokens.Issue(user.User.Id, user.User.AuthVersion)
		if err != nil {
			t.Fatal(err)
		}
		if err = testRun.Record("redis", s.RedisKey("user", strconv.FormatInt(user.User.Id, 10))); err != nil {
			t.Fatal(err)
		}
	}
	newOrder := func(no, amount string, methods ...string) types.PayMerchantBalanceRequest {
		t.Helper()
		in := orderFixture(no)
		in.AmountUsd = amount
		in.Methods = methods
		_, raw := call("POST", "/v1/merchant/orders", merchant, in, 200, "OK")
		var order types.MerchantOrderData
		if err := json.Unmarshal(raw, &order); err != nil {
			t.Fatal(err)
		}
		_, share, ok := strings.Cut(order.PayUrl, "#/checkout/")
		if !ok {
			t.Fatal(order)
		}
		return types.PayMerchantBalanceRequest{ShareToken: share, OrderIdx: order.Idx, AmountUsd: order.AmountUsd}
	}
	read := func(body types.PayMerchantBalanceRequest, token string) types.MerchantCheckoutData {
		t.Helper()
		_, raw := call("POST", checkout, token, map[string]string{"code": body.ShareToken}, 200, "OK")
		var v types.MerchantCheckoutData
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	setup := readIntegration(t, call, merchant)
	dest := types.ChangeMerchantReturnRequest{MerchantIdx: setup.Credential.MerchantIdx, Operation: bo.ReturnSave, Reason: "enable verified website"}
	for _, bad := range []string{shopReturn + "?next=https://other.example", shopReturn + "/more", "https://another.example/receipt", "https://shop.example.evil.example/receipt"} {
		dest.TargetUrl = bad
		call("POST", returnPath, merchant, dest, 400, "INVALID_ARGUMENT")
	}
	dest.TargetUrl = shopReturn
	exec("ALTER TABLE backoffice_audit ADD CONSTRAINT test_return_audit CHECK (action<>'merchant_checkout_return' OR result<>'success')")
	call("POST", returnPath, merchant, dest, 500, "INTERNAL_ERROR")
	exec("ALTER TABLE backoffice_audit DROP CHECK test_return_audit")
	call("POST", returnPath, merchant, dest, 200, "OK")
	dest.TargetUrl = alternateReturn
	call("POST", returnPath, merchant, dest, 409, "CONFLICT")
	if v := readIntegration(t, call, merchant).CheckoutReturn; v.TargetUrl != shopReturn || v.Version != 1 {
		t.Fatal("stale setting or failed rollback", v)
	}
	in := newOrder("paid-book", "12.50", bo.OrderBalance)
	if v := read(in, tokens[0]); v.ReturnUrl != "" {
		t.Fatal("unpaid order returned a link", v)
	}
	if !read(in, tokens[0]).BalancePaymentAvailable {
		t.Fatal("eligible order unavailable")
	}
	call("POST", pay, "", in, 401, "UNAUTHENTICATED")
	call("POST", pay, tokens[0], in, 422, "INSUFFICIENT_BALANCE")
	for i, a := range actors {
		err := s.Tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
			amount := decimal.NewFromInt(80)
			_, err := s.Accounts.Post(ctx, tx, account.Posting{Source: account.Source{Type: account.BusinessDeposit, ID: int64(700001 + i), Action: account.ActionPost}, Entries: []account.Entry{account.Credit(a.UserID, am.KindUSD, amount), {System: account.SystemUSDClearing, Side: account.SideDebit, Amount: amount}}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	off, err := bo.New(*s.Config.Backoffice, *s.Config.Auth, sqlx.NewSqlConnFromDB(s.DB), s.Tx, s.Users, s.UserIdx, s.Redis, s.Namespace, s.Config.IDSecret, nil, s.Accounts, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = off.PayBalance(ctx, actors[0], in.ShareToken, in.OrderIdx, in.AmountUsd); err == nil {
		t.Fatal("disabled service accepted payment")
	}
	_, rawProfile := call("GET", "/v1/merchant/onboarding", merchant, nil, 200, "OK")
	var profile types.MerchantOnboardingData
	if err = json.Unmarshal(rawProfile, &profile); err != nil {
		t.Fatal(err)
	}
	review := "/v1/admin/merchant-applications/" + profile.MerchantIdx + "/review"
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: profile.Revision, Decision: bo.Pause, Reason: "pause receipts"}, 200, "OK")
	if read(in, tokens[0]).BalancePaymentAvailable {
		t.Fatal("paused checkout enabled")
	}
	call("POST", pay, tokens[0], in, 403, "PERMISSION_DENIED")
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: profile.Revision + 1, Decision: bo.Resume, Reason: "resume receipts"}, 200, "OK")
	changed := in
	changed.AmountUsd = "0.01"
	call("POST", pay, tokens[0], changed, 409, "CONFLICT")
	chain := newOrder("chain-only", "1", bo.OrderChain)
	call("POST", pay, tokens[0], chain, 409, "CONFLICT")
	// A processing order can expire before the original transaction is resolved.
	reviewPath := "/v1/admin/payment-reviews/" + chain.OrderIdx
	quote := strings.Repeat("d", 32)
	request := reviewPath + "?quoteIdx=" + quote
	call("GET", request, merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", reviewPath, admin, nil, 400, "INVALID_ARGUMENT")
	call("GET", request, admin, nil, 404, "NOT_FOUND")
	exec(`INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at)
        VALUES(?,?,'{"AssetID":"solana-devnet:sol","PayQuantity":"0.000123456","WalletAddress":"payer","Recipient":"collector","SolMessage":"private-wire"}',UTC_TIMESTAMP(3)+INTERVAL 10 MINUTE)`, quote, actors[0].UserID)
	exec("UPDATE merchant_order SET state='processing',sol_quote_idx=?,sol_payer_id=?,sol_accepted_at=UTC_TIMESTAMP(3) WHERE order_no='chain-only'", quote, actors[0].UserID)
	_, evidence := call("GET", request, admin, nil, 200, "OK")
	var evidenceData types.AdminPaymentReviewData
	if e := json.Unmarshal(evidence, &evidenceData); e != nil || evidenceData.OrderIdx != chain.OrderIdx || evidenceData.ExpectedQuantity != "0.000123456" || evidenceData.AmountUsd != "1.00" || evidenceData.UserIdx == "" || evidenceData.CanAssign || evidenceData.History == nil || strings.Contains(string(evidence), "private-wire") {
		t.Fatal("pending payment evidence", e, string(evidence))
	}
	cmd := types.AssignPaymentReviewRequest{QuoteIdx: quote, Revision: 0, Owner: "ops", NextCheckAt: evidenceData.AsOf + 60000, Signature: "not-signed", MissingEvidence: "receipt"}
	call("POST", reviewPath+"/assign", merchant, cmd, 401, "UNAUTHENTICATED")
	call("POST", reviewPath+"/assign", admin, cmd, 409, "CONFLICT")
	credit := types.CreditMerchantSolRequest{QuoteIdx: quote, MerchantIdx: profile.MerchantIdx, UserIdx: evidenceData.UserIdx, AmountUsd: "1.00",
		Signature: "not-signed", Reason: "verify pending payment"}
	call("POST", reviewPath+"/credit-sol", merchant, credit, 401, "UNAUTHENTICATED")
	call("POST", reviewPath+"/credit-sol", admin, credit, 409, "CONFLICT")
	exec("UPDATE merchant_order SET state='open',sol_quote_idx=NULL,sol_payer_id=NULL,sol_accepted_at=NULL WHERE order_no='chain-only'")
	call("GET", request, admin, nil, 404, "NOT_FOUND")
	exec("UPDATE user SET payment_restricted_until=TIMESTAMPADD(HOUR,1,UTC_TIMESTAMP()) WHERE id=?", actors[0].UserID)
	call("POST", pay, tokens[0], in, 423, "PAYMENT_RESTRICTED")
	exec("UPDATE user SET payment_restricted_until=NULL WHERE id=?", actors[0].UserID)
	payerIdx, _ := s.UserIdx.Encode(actors[0].UserID)
	recipientIdx, _ := s.UserIdx.Encode(actors[1].UserID)
	checkPaymentRestrictions(t, s, call, admin, merchant, tokens[0], payerIdx, recipientIdx, in)
	hook := sink.setup(t, s, merchant, profile.MerchantIdx, call)
	exec("ALTER TABLE merchant_delivery ADD CONSTRAINT test_webhook_fault CHECK (order_id IS NULL)")
	call("POST", pay, tokens[0], in, 500, "INTERNAL_ERROR")
	if read(in, tokens[0]).State != bo.OrderOpen {
		t.Fatal("broken webhook outbox committed a payment")
	}
	exec("ALTER TABLE merchant_delivery DROP CHECK test_webhook_fault")
	exec("ALTER TABLE event_outbox ADD CONSTRAINT test_payment_event_fault CHECK (kind<>'merchant.balance_paid')")
	call("POST", pay, tokens[0], in, 500, "INTERNAL_ERROR")
	if read(in, tokens[0]).State != bo.OrderOpen {
		t.Fatal("event failure committed order")
	}
	exec("ALTER TABLE event_outbox DROP CHECK test_payment_event_fault")
	type attempt struct {
		which int
		err   error
	}
	race := func(body types.PayMerchantBalanceRequest, contenders ...int) []int {
		t.Helper()
		start := make(chan struct{})
		done := make(chan attempt, len(contenders))
		for _, i := range contenders {
			go func() {
				<-start
				_, err := s.Backoffice.PayBalance(ctx, actors[i], body.ShareToken, body.OrderIdx, body.AmountUsd)
				done <- attempt{i, err}
			}()
		}
		close(start)
		var winners []int
		for range contenders {
			r := <-done
			if r.err == nil {
				winners = append(winners, r.which)
			} else {
				var failure *apperror.Error
				if !errors.As(r.err, &failure) || failure.Code != apperror.Conflict {
					t.Fatal("unexpected competing payment error", r.err)
				}
			}
		}
		return winners
	}
	if winners := race(in, 0, 0); len(winners) != 2 {
		t.Fatal("same payer replay", winners)
	}
	// The personal transfer block did not prevent the payment. Blocking new
	// payments now cannot suppress the original receipt.
	changeRestriction(t, call, admin, payerIdx, "merchant_payment", "restrict")
	_, raw := call("POST", pay, tokens[0], in, 200, "OK")
	changeRestriction(t, call, admin, payerIdx, "merchant_payment", "restore")
	changeRestriction(t, call, admin, payerIdx, "transfer", "restore")
	var paid types.MerchantCheckoutData
	if err := json.Unmarshal(raw, &paid); err != nil || paid.PaymentIdx == "" || paid.PaidAt == 0 || paid.FeeUsd != "0.00" || paid.PaidMethod != bo.OrderBalance || paid.State != bo.OrderPaid || paid.BalancePaymentAvailable {
		t.Fatal("receipt", paid, err)
	}
	for _, scope := range []string{"account", "payments"} {
		paidHistory := scope + "&status=completed&businessIdx=" + paid.PaymentIdx
		if page := businessHistory(t, call, tokens[0], paidHistory); len(page.Items) != 1 || page.Items[0].MerchantOrderToken != in.ShareToken || page.Items[0].BusinessType != "payment" {
			t.Fatal("payer missing order receipt", page)
		}
		if page := businessHistory(t, call, tokens[1], paidHistory); len(page.Items) != 0 {
			t.Fatal("visitor gained checkout token", page)
		}
	}
	// A discrepancy must link back to the original public ids without exposing a checkout token.
	exec("UPDATE merchant_order SET amount_usd=amount_usd+0.01 WHERE order_no='paid-book'")
	_, reportBody := call("GET", "/v1/admin/reconciliation?scope=document", admin, nil, 200, "OK")
	var report types.AdminReconciliationData
	if err := json.Unmarshal(reportBody, &report); err != nil || report.Document != 1 || len(report.Items) != 1 {
		t.Fatal("expected one paid amount difference", err, report)
	}
	issue := report.Items[0]
	if issue.Idx != in.OrderIdx || issue.Kind != bo.ReconcilePayment || issue.DifferenceUsd != "-0.01" || issue.MerchantIdx != profile.MerchantIdx {
		t.Fatal("wrong payment discrepancy", issue)
	}
	_, lineBody := call("GET", "/v1/admin/reconciliation/evidence?kind=payment&idx="+issue.Idx, admin, nil, 200, "OK")
	var lines types.AdminReconciliationEvidenceData
	if err := json.Unmarshal(lineBody, &lines); err != nil || len(lines.Items) != 2 || lines.HasMore || strings.Contains(string(lineBody), in.ShareToken) {
		t.Fatal("payment evidence", err)
	}
	for _, line := range lines.Items {
		if line.VoucherIdx == "" || line.BusinessIdx != paid.PaymentIdx || line.OrderNo != "paid-book" {
			t.Fatal("missing original reference", line)
		}
	}
	exec("UPDATE merchant_order SET amount_usd=amount_usd-0.01 WHERE order_no='paid-book'")
	owner, visitor := read(in, tokens[0]), read(in, tokens[1])
	if owner.PaymentIdx != paid.PaymentIdx || owner.ReturnUrl != shopReturn || paid.ReturnUrl != shopReturn || visitor.PaymentIdx != "" || visitor.ReturnUrl != "" {
		t.Fatal("receipt recovery or privacy")
	}
	// The other service instance has no approved URLs. Removing approval
	// must hide the destination even when the selection remains stored.
	original, e := off.Checkout(ctx, in.ShareToken)
	if e != nil {
		t.Fatal(e)
	}
	if status, e := off.CheckoutStatus(ctx, original, actors[0]); e != nil || status.ReturnURL != "" || status.PaymentIdx != paid.PaymentIdx {
		t.Fatal("removed target still reachable", e)
	}
	dest.ExpectedVersion = 1
	call("POST", returnPath, merchant, dest, 200, "OK")
	if again := newOrder("paid-book", "12.50", bo.OrderBalance); again != in || read(in, tokens[0]).ReturnUrl != "" {
		t.Fatal("replacement repointed an existing order")
	}
	dest.Operation, dest.TargetUrl, dest.ExpectedVersion = bo.ReturnDisable, "", 2
	call("POST", returnPath, merchant, dest, 200, "OK")
	dest.Operation, dest.TargetUrl, dest.ExpectedVersion = bo.ReturnSave, shopReturn, 3
	call("POST", returnPath, merchant, dest, 200, "OK")
	if v := read(in, tokens[0]); v.PaymentIdx != paid.PaymentIdx || v.ReturnUrl != "" {
		t.Fatal("re-enabled old order", v)
	}
	if _, err = off.PayBalance(ctx, actors[0], in.ShareToken, in.OrderIdx, in.AmountUsd); err != nil {
		t.Fatal("disabled channel lost receipt", err)
	}
	_, entries := call("GET", "/v1/user/account-entries", tokens[0], nil, 200, "OK")
	if !strings.Contains(string(entries), paid.PaymentIdx) || !strings.Contains(string(entries), in.ShareToken) {
		t.Fatal("missing payment in payer statement")
	}
	call("POST", pay, tokens[1], in, 409, "CONFLICT")
	_, raw = call("POST", "/v1/merchant/orders/paid-book/close", merchant, nil, 200, "OK")
	var detail types.MerchantOrderData
	if err := json.Unmarshal(raw, &detail); err != nil || detail.State != bo.OrderPaid || detail.PaymentIdx != paid.PaymentIdx {
		t.Fatal("merchant receipt", detail, err)
	}
	sink.checkPayment(t, s, merchant, admin, hook, detail, call)
	var amount, payable string
	var vouchers, events int
	if err := s.DB.QueryRow(`SELECT a.balance,m.balance_usd,(SELECT COUNT(*) FROM ledger_voucher WHERE business_type='payment'),(SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.balance_paid') FROM user_account a JOIN merchant_payable m WHERE a.kind='usd_balance' AND a.user_id=?`, actors[0].UserID).Scan(&amount, &payable, &vouchers, &events); err != nil || !decimal.RequireFromString(amount).Equal(decimal.RequireFromString("67.50")) || payable != "12.50" || vouchers != 1 || events != 1 {
		t.Fatal("accounting", amount, payable, vouchers, events, err)
	}

	// A collection pause must not interrupt a paid order's refund or its accounting.
	current := managedMerchant(t, call, admin, bo.LookupMerchant, profile.MerchantIdx).Profile
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: current.Revision, Decision: bo.Pause, Reason: "check refund during pause"}, 200, "OK")
	checkBalanceRefund(t, s, admin, merchant, tokens, actors[0].UserID, in, detail, call, sink)
	completed := managedOrders(t, call, admin, current.MerchantIdx, "?orderIdx="+detail.Idx)
	if len(completed) != 1 || completed[0].RefundState != bo.RefundCompleted || completed[0].State != bo.OrderPaid || completed[0].PostedAt == 0 {
		t.Fatal("admin lost refund receipt", completed)
	}
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: current.Revision, Decision: bo.Resume, Reason: "stale revision"}, 409, "CONFLICT")
	call("POST", review, admin, types.ReviewMerchantApplicationRequest{Revision: current.Revision + 1, Decision: bo.Resume, Reason: "resume receipts"}, 200, "OK")

	// $12.50 merchant + $7.50 personal consumes the entire $20 UTC budget.
	exec("INSERT INTO transfer_limit_plan(name,min_amount,max_amount,daily_outgoing_limit,creator_id,request_key) VALUES('Order test',0.01,20,20,0,'merchant-balance-test')")
	exec("UPDATE user SET transfer_limit_plan_id=(SELECT id FROM transfer_limit_plan WHERE request_key='merchant-balance-test') WHERE id=?", actors[0].UserID)
	// The completed refund does not restore today's gross spending limit.
	_, raw = call("GET", "/v1/admin/transfer-limit-plans", admin, nil, 200, "OK")
	var catalog types.LimitPlansData
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	_, raw = call("GET", "/v1/admin/users/"+payerIdx+"/transfer-limit-plan/preview?planIdx="+catalog.DefaultPlan.Idx, admin, nil, 200, "OK")
	var impact types.UserLimitPlanPreviewData
	if err := json.Unmarshal(raw, &impact); err != nil || impact.Current.UsedToday != "12.50" || impact.MaxBefore != "7.50" ||
		impact.RemainingAfter != "487.50" || impact.MaxAfter != "100.00" {
		t.Fatal("shared merchant payment usage after refund", impact, err)
	}
	recipient, _ := s.UserIdx.Encode(actors[1].UserID)
	person := map[string]string{"recipientIdx": recipient, "amount": "8.00", "requestKey": "merchant_daily_test_01"}
	call("POST", "/v1/user/transfers", tokens[0], person, 422, "TRANSFER_DAILY_LIMIT")
	competing := newOrder("daily-race", "7.50", bo.OrderBalance)
	personalDone := make(chan error, 1)
	go func() {
		_, e := s.Transfers.Submit(ctx, actors[0], transfer.Request{Key: "merchant_daily_race_01", RecipientID: actors[1].UserID, Amount: decimal.RequireFromString("7.50")})
		personalDone <- e
	}()
	_, checkoutErr := s.Backoffice.PayBalance(ctx, actors[0], competing.ShareToken, competing.OrderIdx, competing.AmountUsd)
	personalErr := <-personalDone
	if (checkoutErr == nil) == (personalErr == nil) || !errors.Is(errors.Join(checkoutErr, personalErr), transfer.ErrDailyLimit) {
		t.Fatal("shared budget race", checkoutErr, personalErr)
	}
	_, raw = call("GET", "/v1/user/transfer-policy", tokens[0], nil, 200, "OK")
	var policy types.TransferPolicyData
	if err = json.Unmarshal(raw, &policy); err != nil || policy.UsedToday != "20.00" || policy.RemainingToday != "0.00" {
		t.Fatal(policy, err)
	}
	person["amount"] = "0.01"
	call("POST", "/v1/user/transfers", tokens[0], person, 422, "TRANSFER_DAILY_LIMIT")
	next := newOrder("joint-budget", "0.01", bo.OrderBalance)
	call("POST", pay, tokens[0], next, 422, "TRANSFER_DAILY_LIMIT")
	exec("UPDATE user SET transfer_limit_plan_id=1 WHERE id=?", actors[0].UserID)
	two := newOrder("two-payers", "2.00", bo.OrderBalance)
	if winners := race(two, 0, 1); len(winners) != 1 {
		t.Fatal("competing payers", winners)
	}
	hookStep(t, s, false) // payments after disabling the webhook create no deliveries
	stale := actors[0]
	stale.AuthVersion++
	if _, err := s.Backoffice.PayBalance(ctx, stale, next.ShareToken, next.OrderIdx, next.AmountUsd); err == nil {
		t.Fatal("stale auth")
	}
	exp := newOrder("expired-pay", "1.00", bo.OrderBalance)
	exec("UPDATE merchant_order SET created_at=TIMESTAMPADD(MINUTE,-1,UTC_TIMESTAMP(3)),expires_at=UTC_TIMESTAMP(3) WHERE order_no='expired-pay'")
	call("POST", pay, tokens[0], exp, 409, "CONFLICT")
	closed := newOrder("close-race", "1", bo.OrderBalance)
	auth, err := s.Backoffice.Authenticate(ctx, bo.Merchant, merchant, "order-close-race")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, e := s.Backoffice.CloseOrder(bo.WithAuthorization(ctx, auth), "close-race"); done <- e }()
	_, payErr := s.Backoffice.PayBalance(ctx, actors[1], closed.ShareToken, closed.OrderIdx, closed.AmountUsd)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	end := read(closed, tokens[1])
	if (payErr == nil && end.State != bo.OrderPaid) || (payErr != nil && end.State != bo.OrderClosed) {
		t.Fatal("pay versus close", payErr, end)
	}
}
