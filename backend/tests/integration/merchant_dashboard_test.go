//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestMerchantDashboard(t *testing.T) {
	ctx, db, ledger, s, _ := settlementFixture(t, "dashboard", false)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	seedSettlementPayable(t, ctx, db, ledger, s, chainassets.SolanaDevnetSOL, settlementWallet)
	read := func() bo.MerchantDashboard {
		t.Helper()
		v, err := s.OwnMerchantDashboard(ctx, merchant)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	list := func(view string, count int) []bo.OrderListItem {
		t.Helper()
		rows, err := s.OrderList(ctx, 1, bo.OrderFilter{View: view})
		if err != nil || len(rows) != count {
			t.Fatal(view, len(rows), err)
		}
		return rows
	}
	idx := func(kind bo.Realm, id int64) string {
		t.Helper()
		v, err := s.Idx(kind, id)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	statement := func(view, orderNo, settlementIdx string, count int) []bo.StatementItem {
		t.Helper()
		data, err := s.OwnMerchantStatement(ctx, merchant, bo.StatementFilter{Page: 1, Mode: bo.StatementPage, View: view, OrderNo: orderNo, SettlementIdx: settlementIdx})
		if err != nil || data.State != bo.StatementReady || data.HasMore || len(data.Items) != count {
			t.Fatalf("statement %s want %d got %+v, %v", view, count, data, err)
		}
		return data.Items
	}
	reconcile := func(count int) {
		t.Helper()
		var payable, refund, held, available decimal.Decimal
		for _, r := range statement(bo.StatementAll, "", "", count) {
			payable = payable.Add(r.Payable)
			refund = refund.Add(r.RefundHeld)
			held = held.Add(r.SettlementHeld)
			available = available.Add(r.Available())
		}
		v, err := s.OwnMerchantFunds(ctx, merchant)
		if err != nil || !payable.Equal(v.Payable) || !refund.Equal(v.RefundHeld) || !held.Equal(v.SettlementHeld) || !available.Equal(v.Available) {
			t.Fatal("statement mismatch", payable, refund, held, available, v, err)
		}
	}
	// A payment posted today counts even when the order was created yesterday.
	mustExec(t, db, "UPDATE merchant_order SET created_at=UTC_DATE()-INTERVAL 1 MINUTE WHERE order_no='book'")
	mustExec(t, db, "UPDATE ledger_voucher SET created_at=UTC_DATE() WHERE business_type=? AND action=?", account.BusinessPayment, account.ActionPost)
	order := list(bo.OrderViewToday, 1)[0]
	if v := read(); !order.PostedAt.Valid || v.TodayPaidCount != 1 || v.TodayPaid.StringFixed(2) != "12.50" || v.Available.StringFixed(2) != "12.50" {
		t.Fatal(v)
	}
	reconcile(1)
	q, err := s.QuoteSolSettlement(ctx, merchant, settlementRates{}, 1, "10")
	if err != nil {
		t.Fatal(err)
	}
	settlement := idx(bo.SolSettlementRealm, q.Id)
	if _, err = s.ApplySolSettlement(ctx, merchant, settlement, bo.SettlementConsent{}); err != nil {
		t.Fatal(err)
	}
	refund := bo.ApplyRefund{OrderNo: order.OrderNo, PaymentIdx: idx(bo.PaymentRealm, order.Id), Attempt: 1, AmountUSD: "12.50", Reason: "return"}
	if _, err = s.ApplyBalanceRefund(ctx, refund); err != nil {
		t.Fatal(err)
	}
	if v := read(); v.AttentionCount != 1 || v.RefundingCount != 1 || v.Refunding.StringFixed(2) != "12.50" || !v.RefundHeld.IsZero() || v.SettlementHeld.StringFixed(2) != "10.00" || v.Available.StringFixed(2) != "2.50" {
		t.Fatal(v)
	}
	if r := list(bo.OrderViewAttention, 1)[0]; r.DeliveryState == bo.DeliveryAttention || r.RefundState != bo.RefundAwaitingFunds {
		t.Fatal(r)
	}
	reconcile(2) // Waiting for funds is not a reservation.
	statement(bo.StatementRefund, order.OrderNo, "", 0)
	if rows, err := s.OwnSolSettlements(ctx, merchant, 1, settlement); err != nil || len(rows) != 1 || rows[0].Id != q.Id {
		t.Fatal("settlement link", rows, err)
	}
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('ops@example.test','unused',0)")
	if err = testRun.Record("redis", testRun.Name("redis", "dashboard")+":backoffice:account:admin:1"); err != nil {
		t.Fatal(err)
	}
	reviewer := bo.Actor{Realm: bo.Admin, ID: 1, Version: 1}
	if report := checkBalanced(t, ctx, s, reviewer); !report.RefundHeld.IsZero() || report.SettlementHeld.StringFixed(2) != "10.00" {
		t.Fatal("waiting for funds counted as reserved", report)
	}
	evidence, more, e := s.AdminReconciliationEvidence(ctx, reviewer, bo.ReconcileSettlementHeld, idx(bo.MerchantProfile, 1), 1)
	if e != nil || more || len(evidence) != 1 || evidence[0].BusinessID != q.Id || evidence[0].Amount.String() != "10" {
		t.Fatal("settlement held", evidence, e)
	}
	workCounts, work, err := s.AdminWorkbench(ctx, reviewer, bo.WorkSettlement, bo.WorkOldest, 1)
	if err != nil || workCounts.Refund != 1 || workCounts.Settlement != 1 || len(work) != 1 || work[0].Idx != settlement || work[0].Amount.Decimal.StringFixed(2) != "10.00" {
		t.Fatal("settlement work", workCounts, work, err)
	}
	target := bo.QueuePage{Page: 1, FocusIdx: settlement}
	if rows, e := s.PendingSolSettlements(ctx, reviewer, target); e != nil || len(rows) != 1 || rows[0].Id != q.Id {
		t.Fatal("focused settlement", e)
	}
	admin := bo.Actor{Realm: bo.Super}
	if _, err = s.RejectSolSettlement(ctx, admin, settlement, bo.SettlementReview{Reason: "release"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyBalanceRefund(ctx, refund); err != nil {
		t.Fatal(err)
	}
	if rows, e := s.PendingSolSettlements(ctx, reviewer, target); e != nil || len(rows) != 0 {
		t.Fatal("rejected settlement in queue", e)
	}
	reconcile(4)
	if report := checkBalanced(t, ctx, s, reviewer); !report.SettlementHeld.IsZero() || report.RefundHeld.StringFixed(2) != "12.50" {
		t.Fatal(report)
	}
	evidence, more, e = s.AdminReconciliationEvidence(ctx, reviewer, bo.ReconcileRefundHeld, idx(bo.MerchantProfile, 1), 1)
	if e != nil || more || len(evidence) != 1 || evidence[0].OrderNo != "book" || evidence[0].Amount.String() != "12.5" {
		t.Fatal("refund held", evidence, e)
	}
	if events := statement(bo.StatementAll, "", settlement, 2); events[0].Kind != bo.StatementSettlementRelease || events[1].Kind != bo.StatementSettlementHold {
		t.Fatal(events)
	}
	list(bo.OrderViewAttention, 0)
	if r := list(bo.OrderViewRefunding, 1)[0]; r.RefundState != bo.RefundPending {
		t.Fatal(r)
	}
	if v := read(); v.AttentionCount != 0 || !v.Available.IsZero() || v.RefundHeld.StringFixed(2) != "12.50" || !v.SettlementHeld.IsZero() {
		t.Fatal(v)
	}
	held, err := s.LatestBalanceRefund(ctx, order.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReviewBalanceRefund(ctx, admin, bo.ReviewRefund{RefundIdx: idx(bo.RefundRealm, held.Id), PaymentIdx: refund.PaymentIdx, AmountUSD: refund.AmountUSD, Decision: bo.Approve, Reason: "approved"}); err != nil {
		t.Fatal(err)
	}
	reconcile(5)
	if report := checkBalanced(t, ctx, s, reviewer); !report.Payable.IsZero() || !report.RefundHeld.IsZero() {
		t.Fatal(report)
	}
	if events := statement(bo.StatementRefund, order.OrderNo, "", 2); events[0].Kind != bo.StatementRefundDebit || !events[0].Available().IsZero() || events[1].Kind != bo.StatementRefundHold {
		t.Fatal(events)
	}
	statement(bo.StatementAll, order.OrderNo, "", 3)
	statement(bo.StatementAll, "other", "", 0)
	// Two failed callback events for one refunded order must not double its gross receipts.
	res, err := db.Exec("UPDATE merchant_delivery SET state=?,due_at=NULL WHERE order_id=?", bo.DeliveryAttention, order.Id)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	list(bo.OrderViewRefunding, 0)
	if r := list(bo.OrderViewAttention, 1)[0]; r.DeliveryState != bo.DeliveryAttention || r.RefundState != bo.RefundCompleted {
		t.Fatal(r)
	}
	if v := read(); v.OrderCount != 1 || v.AttentionCount != 1 || v.RefundingCount != 0 || v.TodayPaid.StringFixed(2) != "12.50" || !v.Available.IsZero() {
		t.Fatal(v)
	}
	mustExec(t, db, "UPDATE merchant_delivery SET state=?,attempts=1 WHERE order_id=? AND event_version=1", bo.DeliveryDone, order.Id)
	mustExec(t, db, `INSERT INTO merchant_delivery_attempt(delivery_id,attempt,endpoint_version,outcome,finished_at)
        SELECT id,1,1,IF(event_version=1,'accepted','timeout'),UTC_TIMESTAMP(6) FROM merchant_delivery WHERE order_id=?`, order.Id)
	filter := bo.OrderFilter{View: bo.OrderViewToday, RefundState: bo.RefundCompleted, DeliveryState: bo.DeliveryAttention, PaymentState: bo.OrderPaid}
	file, state, err := s.OrderExport(ctx, filter)
	if err != nil || state != bo.OrderExportReady || len(file) != 1 || file[0].Id != order.Id {
		t.Fatal("refund notification failure was hidden", state, err)
	}
	history, err := s.MerchantOrderHistory(ctx, order.OrderNo)
	if err != nil || !history.PaidChain.IsZero() || history.PaidBalance.StringFixed(2) != "12.50" || !history.PostedAt.Equal(order.PostedAt.Time) {
		t.Fatal("receipt history", err)
	}
	counts := map[string]int{}
	for i, event := range history.Events {
		if i > 0 && history.Events[i-1].At.After(event.At) {
			t.Fatal("timeline is not chronological")
		}
		counts[event.Kind]++
		if event.Kind == bo.DeliveryAttemptEvent && event.EventVersion == 2 && event.Outcome != "timeout" {
			t.Fatal(event)
		}
	}
	if counts[bo.DeliveryAttemptEvent] != 2 || counts[bo.DeliveryQueuedEvent] != 2 || counts[bo.RefundSubmittedEvent] != 1 || counts[bo.RefundReturnedEvent] != 1 || counts[bo.OrderPaidEvent] != 1 {
		t.Fatal(counts)
	}
	mustExec(t, db, "UPDATE ledger_voucher SET created_at=UTC_DATE()-INTERVAL 1 MICROSECOND WHERE business_type=? AND action=?", account.BusinessPayment, account.ActionPost)
	list(bo.OrderViewToday, 0)
	if v := read(); v.TodayPaidCount != 0 || !v.TodayPaid.IsZero() {
		t.Fatal(v)
	}
}

func checkCombinedHistory(t *testing.T, ctx context.Context, s *bo.Service, no, balance string) {
	t.Helper()
	h, err := s.MerchantOrderHistory(ctx, no)
	if err != nil || h.PaidBalance.StringFixed(2) != balance || !h.PaidChain.IsPositive() || !h.PaidBalance.Add(h.PaidChain).Equal(h.Order.AmountUsd) || h.PostedAt.IsZero() {
		t.Fatal("paid order split", h.PaidBalance, h.PaidChain, err)
	}
}

func TestMerchantOrderExport(t *testing.T) {
	ctx, db, _, s, _ := settlementFixture(t, "order_export", false)
	// Include the last millisecond of a UTC day. More than a page must be returned.
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,created_at,expires_at)
        WITH RECURSIVE digits AS (SELECT 0 AS d UNION ALL SELECT d+1 FROM digits WHERE d<9),
        seq AS (SELECT a.d+10*b.d+100*c.d+1000*e.d+1 AS n FROM digits a CROSS JOIN digits b CROSS JOIN digits c CROSS JOIN digits e)
        SELECT 1,CONCAT('day-',n),'Store','Book',12.50,15,'balance',LPAD(n,32,'0'),'https://example.test','closed','2026-01-31 23:59:59.999','2026-02-01 00:14:59.999' FROM seq WHERE n<=?`, bo.OrderExportLimit+1)
	filter := bo.OrderFilter{View: bo.OrderViewAll, CreatedFrom: "2026-01-31", CreatedTo: "2026-01-31"}
	if rows, state, err := s.OrderExport(ctx, filter); err != nil || state != bo.OrderExportTooMany || len(rows) != 0 {
		t.Fatal("truncated export", len(rows), state, err)
	}
	mustExec(t, db, "UPDATE merchant_order SET created_at='2026-02-01' WHERE order_no='day-1'")
	if rows, state, err := s.OrderExport(ctx, filter); err != nil || state != bo.OrderExportReady || len(rows) != bo.OrderExportLimit {
		t.Fatal("inclusive date range", len(rows), state, err)
	}
	filter.CreatedFrom, filter.CreatedTo = "2026-02-01", ""
	filter.MinUSD = "0.00"
	if rows, err := s.OrderList(ctx, 1, filter); err != nil || len(rows) != 1 || rows[0].OrderNo != "day-1" {
		t.Fatal("midnight", len(rows), err)
	}
	filter.MaxUSD = "12.49"
	if rows, err := s.OrderList(ctx, 1, filter); err != nil || len(rows) != 0 {
		t.Fatal("maximum amount", len(rows), err)
	}
}

// Some chain fixtures seed extra payable directly. Reconcile the full
// reservation history and number of debits independently of that seed.
func checkRefundStatement(t *testing.T, ctx context.Context, s *bo.Service, held string, completed int) []bo.StatementItem {
	t.Helper()
	merchant := bo.Actor{ID: 1, Version: 1, Realm: bo.Merchant}
	v, err := s.OwnMerchantStatement(ctx, merchant, bo.StatementFilter{Page: 1, Mode: bo.StatementPage, View: bo.StatementRefund})
	if err != nil {
		t.Fatal(err)
	}
	var total decimal.Decimal
	count := 0
	for _, r := range v.Items {
		total = total.Add(r.RefundHeld)
		if r.Kind == bo.StatementRefundDebit && r.Payable.IsNegative() {
			count++
		}
	}
	expected, err := decimal.NewFromString(held)
	if err != nil || v.HasMore || !total.Equal(expected) || count != completed {
		t.Fatal("refund statement", held, completed, v.Items, err)
	}
	return v.Items
}

func TestMerchantStatementExport(t *testing.T) {
	ctx, db, _, s, _ := settlementFixture(t, "statement_export", false)
	merchant := bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
        VALUES(1,1,?,?,?,'approved')`, chainassets.SolanaDevnet, chainassets.SolanaDevnetSOL, settlementWallet)
	// Same millisecond for every hold. Verify the secondary sort across pages.
	mustExec(t, db, `INSERT INTO merchant_sol_settlement
        (id,merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,submitted_at)
        WITH RECURSIVE digits AS (SELECT 0 AS d UNION ALL SELECT d+1 FROM digits WHERE d<9),
        seq AS (SELECT a.d+10*b.d+100*c.d+1000*e.d+1 AS n FROM digits a CROSS JOIN digits b CROSS JOIN digits c CROSS JOIN digits e)
        SELECT n,1,1,'solana-devnet',?,?,'sender',10,100,'test','1',99995000,5000,'2026-02-01 00:01:00','pending','2026-01-31 23:59:59.999'
        FROM seq WHERE n<=?`, chainassets.SolanaDevnetSOL, settlementWallet, bo.StatementExportLimit+1)
	f := bo.StatementFilter{View: bo.StatementAll, Mode: bo.StatementExport, Page: 1, FromDate: "2026-01-31", ToDate: "2026-01-31"}
	if data, e := s.OwnMerchantStatement(ctx, merchant, f); e != nil || data.State != bo.StatementTooMany || len(data.Items) != 0 {
		t.Fatal("truncated file", data.State, len(data.Items), e)
	}
	mustExec(t, db, "UPDATE merchant_sol_settlement SET submitted_at='2026-02-01' WHERE id=1")
	if data, e := s.OwnMerchantStatement(ctx, merchant, f); e != nil || data.State != bo.StatementReady || len(data.Items) != bo.StatementExportLimit {
		t.Fatal("inclusive day", len(data.Items), e)
	}
	f.Mode = bo.StatementPage
	for _, page := range []int64{1, 2, bo.StatementExportLimit / bo.PageSize} {
		f.Page = page
		data, e := s.OwnMerchantStatement(ctx, merchant, f)
		if e != nil || len(data.Items) != bo.PageSize || data.HasMore != (page*bo.PageSize < bo.StatementExportLimit) || data.Items[0].ReferenceID != bo.StatementExportLimit+1-(page-1)*bo.PageSize {
			t.Fatal("page boundary", page, len(data.Items), data.HasMore, e)
		}
	}
}
