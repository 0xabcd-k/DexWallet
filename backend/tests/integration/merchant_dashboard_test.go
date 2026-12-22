//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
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
	// A payment posted today counts even when the order was created yesterday.
	mustExec(t, db, "UPDATE merchant_order SET created_at=UTC_DATE()-INTERVAL 1 MINUTE WHERE order_no='book'")
	mustExec(t, db, "UPDATE ledger_voucher SET created_at=UTC_DATE() WHERE business_type=? AND action=?", account.BusinessPayment, account.ActionPost)
	order := list(bo.OrderViewToday, 1)[0]
	if v := read(); !order.PostedAt.Valid || v.TodayPaidCount != 1 || v.TodayPaid.StringFixed(2) != "12.50" || v.Available.StringFixed(2) != "12.50" {
		t.Fatal(v)
	}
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
	admin := bo.Actor{Realm: bo.Super}
	if _, err = s.RejectSolSettlement(ctx, admin, settlement, bo.SettlementReview{Reason: "release"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyBalanceRefund(ctx, refund); err != nil {
		t.Fatal(err)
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
