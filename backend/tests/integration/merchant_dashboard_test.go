//go:build integration

package integration

import (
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
		rows, err := s.OrderList(ctx, 1, view)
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
	if r := list(bo.OrderViewAttention, 1)[0]; r.WebhookAttention || r.RefundState != bo.RefundAwaitingFunds {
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
	if r := list(bo.OrderViewAttention, 1)[0]; !r.WebhookAttention || r.RefundState != bo.RefundCompleted {
		t.Fatal(r)
	}
	if v := read(); v.OrderCount != 1 || v.AttentionCount != 1 || v.RefundingCount != 0 || v.TodayPaid.StringFixed(2) != "12.50" || !v.Available.IsZero() {
		t.Fatal(v)
	}
	mustExec(t, db, "UPDATE ledger_voucher SET created_at=UTC_DATE()-INTERVAL 1 MICROSECOND WHERE business_type=? AND action=?", account.BusinessPayment, account.ActionPost)
	list(bo.OrderViewToday, 0)
	if v := read(); v.TodayPaidCount != 0 || !v.TodayPaid.IsZero() {
		t.Fatal(v)
	}
}
