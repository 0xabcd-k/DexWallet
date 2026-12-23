//go:build integration

package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	shared "github.com/0xabcd-k/DexWallet/backend/svc"
)

func checkBalanceRefund(t *testing.T, s *shared.ServiceContext, admin, merchant string, tokens [2]string, payer int64, in types.PayMerchantBalanceRequest, order types.MerchantOrderData, call orderHTTPCall, sink *webhookSink) {
	t.Helper()
	ctx := context.Background()
	path := "/v1/merchant/orders/" + order.OrderNo
	const queue = "/v1/admin/balance-refunds"
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(usd, payable, held string, completed int) {
		t.Helper()
		var ok bool
		err := s.DB.QueryRow(`SELECT a.balance=? AND m.balance_usd=? AND m.refund_held_usd=? AND
   (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_refund')=? AND
   (SELECT COUNT(*) FROM event_outbox WHERE kind='merchant.balance_refunded' AND version=2)=? AND
   (SELECT COUNT(*) FROM merchant_delivery WHERE order_no='paid-book' AND event_version=2)=?
   FROM user_account a JOIN merchant_payable m WHERE a.user_id=? AND a.kind='usd_balance'`, usd, payable, held, completed, completed, completed, payer).Scan(&ok)
		if err != nil || !ok {
			t.Fatal("inconsistent refund accounting", usd, payable, held, completed, err)
		}
	}
	// Both users started with $80. This is the only paid order. Check the
	// merchant and platform views at the same business transitions.
	checkViews := func(users, payable, held, available string) {
		t.Helper()
		_, body := call("GET", "/v1/merchant/funds", merchant, nil, 200, "OK")
		var funds types.MerchantFundsData
		if err := json.Unmarshal(body, &funds); err != nil || funds.IncomeUsd != order.AmountUsd || funds.PayableUsd != payable ||
			funds.RefundHeldUsd != held || funds.SettlementHeldUsd != "0.00" || funds.AvailableUsd != available {
			t.Fatal("merchant funds after payment or refund", err, funds)
		}
		v := managedMerchant(t, call, admin, bo.LookupMerchant, funds.MerchantIdx)
		if v.Profile.State != bo.Paused || v.IncomeUsd != funds.IncomeUsd || v.PayableUsd != payable || v.RefundHeldUsd != held || v.SettlementHeldUsd != funds.SettlementHeldUsd || v.AvailableUsd != available {
			t.Fatal("admin totals do not match merchant during pause", v, funds)
		}
		d := readDashboard(t, call, merchant)
		if d.MerchantIdx != funds.MerchantIdx || d.AvailableUsd != funds.AvailableUsd || d.RefundHeldUsd != funds.RefundHeldUsd || d.SettlementHeldUsd != funds.SettlementHeldUsd {
			t.Fatal("dashboard does not match merchant funds", d, funds)
		}
		_, body = call("GET", "/v1/admin/reconciliation", admin, nil, 200, "OK")
		var report types.AdminReconciliationData
		if err := json.Unmarshal(body, &report); err != nil || report.AvailableUsd != users || report.PayableUsd != payable ||
			report.RefundHeldUsd != held || report.SettlementHeldUsd != "0.00" || report.User+report.Merchant+report.Document+report.Voucher != 0 || len(report.Items) != 0 {
			t.Fatal("unexpected platform reconciliation after payment or refund", err, report)
		}
	}
	checkViews("147.50", "12.50", "0.00", "12.50")
	if !order.RefundEnabled || order.RefundableUsd != "12.50" || order.EventVersion != 1 {
		t.Fatal(order)
	}
	cmd := types.ApplyBalanceRefundRequest{PaymentIdx: order.PaymentIdx, AmountUsd: "12.49", Reason: "customer request", Attempt: 1}
	call("POST", path+"/refund", merchant, cmd, 409, "CONFLICT")
	cmd.AmountUsd = order.AmountUsd
	call("POST", "/v1/merchant/orders/chain-only/refund", merchant, cmd, 404, "NOT_FOUND")
	call("GET", queue, merchant, nil, 401, "UNAUTHENTICATED")
	// Balance receipts must never expose chain refund options.
	if order.TonRefundPreviewAvailable || order.BaseUsdcRefundPreviewAvailable || order.BaseEthRefundPreviewAvailable || order.SolRefundPreviewAvailable || order.UsdcRefundPreviewAvailable || order.TestUsdtRefundAssetId != "" || order.RefundEth != "" || order.RefundSol != "" || order.RefundUsdc != "" {
		t.Fatal("balance order exposed chain refund")
	}
	call("GET", "/v1/admin/base-refunds?page=1", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/base-refunds?page=1", admin, nil, 200, "OK")
	call("POST", "/v1/admin/base-refunds/bad/review", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/ton-refunds?page=1", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/ton-refunds?page=1", admin, nil, 200, "OK")
	call("POST", "/v1/admin/ton-refunds/bad/review", merchant, nil, 401, "UNAUTHENTICATED")
	for _, route := range []string{"/ton-refund", "/ton-usdt-refund", "/ton-refund-fee-preview", "/ton-refund-fee", "/base-eth-refund", "/base-usdc-refund", "/base-refund-fee-preview", "/base-refund-fee"} {
		call("POST", path+route, admin, nil, 401, "UNAUTHENTICATED")
	}
	call("POST", path+"/base-refund-fee-preview", merchant, nil, 409, "CONFLICT")
	call("GET", "/v1/admin/sol-refunds?page=1", merchant, nil, 401, "UNAUTHENTICATED")
	call("GET", "/v1/admin/sol-refunds?page=1", admin, nil, 200, "OK")
	call("POST", path+"/test-usdt-refund", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/test-usdt-refund", merchant, types.ApplyTestUsdtRefundRequest{PaymentIdx: order.PaymentIdx, QuoteIdx: "bad", TestUsdtAssetId: "solana-devnet:usdc", PrincipalTestUsdt: "0.01", PrincipalUsd: "0.01", RefundUsdPerTestUsdt: "1", RefundUsdPerSol: "100", FeeCapSol: "0.000005", FeeCapUsd: "0.00", FundingCapSol: "0", FundingCapUsd: "0.00", Reason: "wrong token"}, 409, "CONFLICT")
	call("POST", path+"/ton-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/ton-usdt-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/base-usdc-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/base-eth-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/test-usdt-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/usdc-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/usdc-refund", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/usdc-refund", merchant, types.ApplyUsdcRefundRequest{PaymentIdx: order.PaymentIdx, QuoteIdx: "bad", Reason: "wrong channel", PrincipalUsdc: "0.1", PrincipalUsd: "0.10", FeeCapSol: "0.000005", FeeCapUsd: "0.00", FundingCapSol: "0", FundingCapUsd: "0.00", RefundUsdPerUsdc: "1", RefundUsdPerSol: "120"}, 400, "INVALID_ARGUMENT")
	call("POST", path+"/sol-refund-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/sol-refund-fee-preview", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/sol-refund-fee-preview", merchant, nil, 409, "CONFLICT")
	call("POST", path+"/sol-refund-fee", admin, nil, 401, "UNAUTHENTICATED")
	call("POST", path+"/sol-refund-fee", merchant, types.AuthorizeSolRefundFeeRequest{QuoteIdx: "invalid", RefundIdx: "bad", PayoutSignature: "unknown", RefundUsdPerSol: "120", AddedSol: "0.000005", AddedUsd: "0.00", FeeCapSol: "0.00001", FeeCapUsd: "0.00"}, 400, "INVALID_ARGUMENT")
	call("POST", path+"/sol-refund", merchant, types.ApplySolRefundRequest{PaymentIdx: order.PaymentIdx, QuoteIdx: "bad", Reason: "wrong channel", PrincipalSol: "0.1", PrincipalUsd: "12.00", FeeCapSol: "0.000005", FeeCapUsd: "0.00", RefundUsdPerSol: "120"}, 400, "INVALID_ARGUMENT")
	apply := func(state string) types.MerchantOrderData {
		t.Helper()
		_, raw := call("POST", path+"/refund", merchant, cmd, 200, "OK")
		var o types.MerchantOrderData
		if json.Unmarshal(raw, &o) != nil || o.RefundState != state || o.RefundIdx == "" || o.RefundAttempt != cmd.Attempt || o.RefundableUsd != "0.00" || o.RefundAmountUsd != order.AmountUsd || o.State != "paid" {
			t.Fatal("refund application", o)
		}
		return o
	}
	exec("UPDATE merchant_payable SET balance_usd=12.49")
	first := apply(bo.RefundAwaitingFunds)
	if list := readReviews(t, call, admin, "?scope=refund"); len(list) != 1 || list[0].Idx != first.RefundIdx || list[0].State != bo.RefundAwaitingFunds || list[0].HeldUsd != "0.00" {
		t.Fatal("unfunded refund", list)
	}
	check("67.50", "12.49", "0", 0)
	review := types.ReviewBalanceRefundRequest{PaymentIdx: order.PaymentIdx, AmountUsd: order.AmountUsd, Decision: bo.Approve, Reason: "verified"}
	endpoint := func(idx string) string { return queue + "/" + idx + "/review" }
	call("POST", endpoint(first.RefundIdx), admin, review, 409, "CONFLICT")
	exec("UPDATE merchant_payable SET balance_usd=12.50")
	if apply(bo.RefundPending).RefundIdx != first.RefundIdx || apply(bo.RefundPending).RefundIdx != first.RefundIdx {
		t.Fatal("duplicate reservation")
	}
	check("67.50", "12.50", "12.50", 0)
	checkViews("147.50", "12.50", "12.50", "0.00")
	review.Decision, review.Reason = bo.RejectRefund, "more information needed"
	call("POST", endpoint(first.RefundIdx), admin, review, 200, "OK")
	call("POST", endpoint(first.RefundIdx), admin, review, 200, "OK")
	check("67.50", "12.50", "0", 0)
	_, raw := call("GET", path, merchant, nil, 200, "OK")
	var o types.MerchantOrderData
	if json.Unmarshal(raw, &o) != nil || o.RefundState != bo.RefundRejected || o.RefundableUsd != "12.50" || o.ReviewReason != review.Reason {
		t.Fatal(o)
	}
	call("POST", path+"/refund", merchant, cmd, 200, "OK") // lost response from the rejected application
	check("67.50", "12.50", "0", 0)
	checkViews("147.50", "12.50", "0.00", "12.50")
	cmd.Attempt++
	cmd.Reason = "new evidence"
	auth, err := s.Backoffice.Authenticate(ctx, bo.Merchant, merchant, "refund-race")
	if err != nil {
		t.Fatal(err)
	}
	race := func(fn func() error) {
		t.Helper()
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- fn() }()
		}
		for range 2 {
			if e := <-done; e != nil {
				t.Fatal(e)
			}
		}
	}
	race(func() error {
		_, e := s.Backoffice.ApplyBalanceRefund(bo.WithAuthorization(ctx, auth), bo.ApplyRefund{OrderNo: order.OrderNo, PaymentIdx: cmd.PaymentIdx, AmountUSD: cmd.AmountUsd, Attempt: cmd.Attempt, Reason: cmd.Reason})
		return e
	})
	second := apply(bo.RefundPending)
	if first.RefundIdx == second.RefundIdx {
		t.Fatal("reused rejected identity")
	}
	cmd.Reason = "different"
	call("POST", path+"/refund", merchant, cmd, 409, "CONFLICT")
	review.Decision, review.Reason = bo.Approve, "confirmed receipt"
	call("POST", endpoint(first.RefundIdx), admin, review, 409, "CONFLICT")
	_, raw = call("GET", queue, admin, nil, 200, "OK")
	var list types.BalanceRefundListData
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 2 || list.Items[0].Idx != second.RefundIdx || list.Items[0].PayerIdx == "" {
		t.Fatal("review queue", list)
	}
	if list := readReviews(t, call, admin, "?scope=refund"); len(list) != 1 || list[0].Idx != second.RefundIdx || list[0].HeldUsd != order.AmountUsd || list[0].OrderNo != order.OrderNo || list[0].MerchantIdx == "" {
		t.Fatal("funded refund", list)
	}
	if list := readReviews(t, call, admin, "?view=history"); len(list) != 1 || list[0].Idx != first.RefundIdx || list[0].After != bo.RefundRejected || list[0].ReviewReason != "more information needed" {
		t.Fatal("review history", list)
	}
	work := readWorkbench(t, call, admin, "?scope=refund")
	if work.Refund != 1 || len(work.Items) != 1 || work.Items[0].Idx != second.RefundIdx || work.Items[0].State != bo.RefundPending || work.Items[0].AmountUsd != order.AmountUsd {
		t.Fatal("refund work", work)
	}
	if d := readWorkbench(t, call, admin, "?scope=refund&page=2"); d.Refund != 1 || len(d.Items) != 0 {
		t.Fatal("lost count on empty page", d)
	}
	_, raw = call("GET", queue+"?focusIdx="+second.RefundIdx, admin, nil, 200, "OK")
	if json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].Idx != second.RefundIdx {
		t.Fatal("focused refund", list)
	}
	call("GET", queue+"?page=2&focusIdx="+second.RefundIdx, admin, nil, 400, "INVALID_ARGUMENT")
	_, raw = call("GET", hookPath, merchant, nil, 200, "OK")
	hook := webhookData(t, raw)
	settings := types.MerchantWebhookCommand{MerchantIdx: hook.MerchantIdx, ExpectedVersion: hook.Version, Operation: bo.WebhookSave, Endpoint: sink.url, Reason: "refund test"}
	call("POST", hookPath, merchant, settings, 200, "OK")
	if w := readIntegration(t, call, merchant).Webhook; w.Endpoint != sink.url || w.Version != hook.Version+1 || w.TestState != bo.WebhookTestNone || w.TestCreatedAt != 0 {
		t.Fatal("old test reused after re-enabling the same URL", w)
	}
	exec("ALTER TABLE merchant_delivery ADD CONSTRAINT test_refund_fault CHECK (event_version=1)")
	call("POST", endpoint(second.RefundIdx), admin, review, 500, "INTERNAL_ERROR")
	check("67.50", "12.50", "12.50", 0)
	checkViews("147.50", "12.50", "12.50", "0.00")
	exec("ALTER TABLE merchant_delivery DROP CHECK test_refund_fault")
	operator, err := s.Backoffice.Authenticate(ctx, bo.Admin, admin, "refund-review-race")
	if err != nil {
		t.Fatal(err)
	}
	race(func() error {
		_, e := s.Backoffice.ReviewBalanceRefund(ctx, operator.Actor, bo.ReviewRefund{RefundIdx: second.RefundIdx, PaymentIdx: review.PaymentIdx, AmountUSD: review.AmountUsd, Decision: review.Decision, Reason: review.Reason})
		return e
	})
	call("POST", endpoint(second.RefundIdx), admin, review, 200, "OK")
	review.Decision = bo.RejectRefund
	call("POST", endpoint(second.RefundIdx), admin, review, 409, "CONFLICT")
	cmd.Attempt++
	call("POST", path+"/refund", merchant, cmd, 409, "CONFLICT")
	call("POST", "/v1/user/merchant-checkout/pay-balance", tokens[0], in, 200, "OK")
	check("80.00", "0", "0", 1)
	checkViews("160.00", "0.00", "0.00", "0.00")
	const report = "/v1/merchant/fund-statement"
	call("GET", report, admin, nil, 401, "UNAUTHENTICATED")
	for _, bad := range []string{"?view=unknown", "?mode=download", "?fromDate=2026-09-31", "?fromDate=2026-03-10&toDate=2026-03-01", "?settlementIdx=bad"} {
		call("GET", report+bad, merchant, nil, 400, "INVALID_ARGUMENT")
	}
	_, file := call("GET", report+"?mode=export&orderNo="+order.OrderNo, merchant, nil, 200, "OK")
	var data types.MerchantStatementData
	if json.Unmarshal(file, &data) != nil || data.State != bo.StatementReady || len(data.Items) != 5 {
		t.Fatal("expected payment, two holds, one release and one debit", string(file))
	}
	debit, payment := data.Items[0], data.Items[4]
	if debit.Kind != bo.StatementRefundDebit || debit.ReferenceIdx != second.RefundIdx || debit.PayableDeltaUsd != "-12.50" || debit.RefundHeldDeltaUsd != "-12.50" || debit.AvailableDeltaUsd != "0.00" ||
		payment.ReferenceIdx != order.PaymentIdx || payment.AvailableDeltaUsd != "12.50" || payment.OccurredAt <= 0 {
		t.Fatal("statement", data)
	}
	var linked bool
	err = s.DB.QueryRow(`SELECT v.original_voucher_id=p.voucher_id AND v.business_id=r.id AND r.state='refunded' AND
 (SELECT COUNT(*) FROM ledger_entry WHERE voucher_id=v.id AND amount=12.50)=2
 FROM merchant_balance_refund r JOIN ledger_voucher v ON v.id=r.voucher_id JOIN merchant_balance_payment p ON p.id=r.order_id`).Scan(&linked)
	if err != nil || !linked {
		t.Fatal("refund voucher missing original payment", err)
	}
	_, raw = call("GET", path, merchant, nil, 200, "OK")
	if json.Unmarshal(raw, &o) != nil || o.State != "paid" || o.RefundState != bo.RefundCompleted || o.RefundableUsd != "0.00" || o.EventVersion != 2 {
		t.Fatal(o)
	}
	for i, token := range tokens {
		_, raw = call("POST", "/v1/user/merchant-checkout", token, map[string]string{"code": in.ShareToken}, 200, "OK")
		var receipt types.MerchantCheckoutData
		if json.Unmarshal(raw, &receipt) != nil || i == 0 && (receipt.RefundIdx != second.RefundIdx || receipt.RefundState != bo.RefundCompleted) || i != 0 && (receipt.RefundIdx != "" || receipt.RefundState != "") {
			t.Fatal("refund privacy", i, receipt.RefundIdx)
		}
	}
	_, raw = call("GET", "/v1/user/account-entries", tokens[0], nil, 200, "OK")
	var entries types.AccountEntriesData
	if json.Unmarshal(raw, &entries) != nil || len(entries.Entries) == 0 {
		t.Fatal("entries missing")
	}
	credit := entries.Entries[0]
	if credit.BusinessIdx != second.RefundIdx || credit.Direction != "in" || credit.Amount != "12.50" || credit.MerchantOrderToken != in.ShareToken {
		t.Fatal(credit)
	}
	checkManagedUser(t, s, admin, merchant, tokens[0], payer, credit, order.PaymentIdx, call)
	// Disabling and then restoring even the same URL requires the merchant
	// to confirm the new version before historical data may be sent to it.
	settings.ExpectedVersion++
	settings.Endpoint, settings.Operation = "", bo.WebhookDisable
	call("POST", hookPath, merchant, settings, 200, "OK")
	hookStep(t, s, true)
	work = readWorkbench(t, call, admin, "?scope=delivery")
	if len(work.Items) != 1 || work.Items[0].Version != 2 || len(sink.received) != 0 {
		t.Fatal("stale endpoint sent refund", work)
	}
	event := work.Items[0].Idx
	delivery := readAdminDelivery(t, call, admin, event)
	if delivery.RetryStatus != "disabled" || delivery.EventType != bo.WebhookRefunded || delivery.RefundIdx != second.RefundIdx ||
		delivery.PaymentIdx != order.PaymentIdx || delivery.EventVersion != 2 || len(delivery.History) != 1 || delivery.History[0].Outcome != "endpoint_changed" {
		t.Fatal("disabled refund", delivery)
	}
	adminRetry := types.RetryAdminDeliveryRequest{ExpectedVersion: delivery.EndpointVersion, ExpectedAttempts: delivery.Attempts, Reason: "retry refund"}
	call("POST", adminDeliveryPath+event+"/retry", admin, adminRetry, 409, "CONFLICT")
	settings.ExpectedVersion++
	settings.Endpoint, settings.Operation = sink.url, bo.WebhookSave
	call("POST", hookPath, merchant, settings, 200, "OK")
	delivery = readAdminDelivery(t, call, admin, event)
	if delivery.RetryStatus != "changed" || delivery.CurrentVersion == delivery.EndpointVersion {
		t.Fatal("changed destination", delivery)
	}
	adminRetry.ExpectedVersion = delivery.CurrentVersion
	call("POST", adminDeliveryPath+event+"/retry", admin, adminRetry, 409, "CONFLICT")
	retry := types.MerchantWebhookCommand{MerchantIdx: hook.MerchantIdx, ExpectedVersion: delivery.CurrentVersion, ExpectedAttempts: delivery.Attempts, EventIdx: event, Operation: bo.WebhookRetry, Reason: "confirm replacement receiver"}
	call("POST", hookPath, merchant, retry, 200, "OK")
	hookStep(t, s, true)
	select {
	case req := <-sink.received:
		var msg bo.WebhookMessage
		if json.Unmarshal(req.data, &msg) != nil || msg.EventIdx != event || msg.Type != bo.WebhookRefunded || msg.RefundIdx != second.RefundIdx || msg.PaymentIdx != order.PaymentIdx || msg.Amount != "12.50" || msg.Version != 2 {
			t.Fatal(msg)
		}
	default:
		t.Fatal("missing signed refund webhook")
	}
	if work = readWorkbench(t, call, admin, "?scope=delivery"); work.Delivery != 0 || work.Refund != 0 {
		t.Fatal("resolved refund or delivery still awaiting action", work)
	}
	checkViews("160.00", "0.00", "0.00", "0.00")
	settings.ExpectedVersion++
	settings.Endpoint, settings.Operation = "", bo.WebhookDisable
	call("POST", hookPath, merchant, settings, 200, "OK")
}
