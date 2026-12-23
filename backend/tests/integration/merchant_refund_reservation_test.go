//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	transfers "github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
)

// Two orders from the same payer fund one merchant. Each refund fits on its
// own, but a quote must never spend the other order's reservation.
func TestMerchantRefundSharedPayable(t *testing.T) {
	f := combinedTONUSDTOrder(t, "refund_shared")
	s, ctx := f.svc, f.ctx
	// Remove the unrelated 9.40 in the archived fixture.
	mustExec(t, f.db, "UPDATE merchant_payable SET balance_usd=3.10 WHERE merchant_id=1")
	const amount = "3.01"
	o, err := s.CreateOrder(ctx, bo.OrderInput{OrderNo: "second", Title: "Second book", AmountUSD: amount, ValidMinutes: 15, Methods: []string{bo.OrderBalance}}, transfers.Config{WebURL: "https://shop.example/"})
	if err != nil {
		t.Fatal(err)
	}
	idx := func(realm bo.Realm, id int64) string {
		t.Helper()
		v, err := s.Idx(realm, id)
		if err != nil || v == "" {
			t.Fatal(realm, id, err)
		}
		return v
	}
	if _, err = s.PayBalance(ctx, user.Actor{UserID: 1, AuthVersion: 1}, o.ShareToken, idx(bo.OrderRealm, o.Id), amount); err != nil {
		t.Fatal(err)
	}
	v, err := s.PreviewMerchantTONUSDTRefund(ctx, tokenRefundQuote(3000000, 105340), "book")
	if err != nil || v.QuoteIdx == "" || v.MaxDebitUSD != "6.11" || v.AvailableUSD != "6.11" {
		t.Fatal("original quote must fit exactly", v, err)
	}
	token := tonUSDTRefundApplication(v)
	cash := bo.ApplyRefund{OrderNo: o.OrderNo, PaymentIdx: idx(bo.PaymentRealm, o.Id), AmountUSD: amount, Reason: "returned second book", Attempt: 1}
	applyCash := func(want string) string {
		t.Helper()
		if _, err := s.ApplyBalanceRefund(ctx, cash); err != nil {
			t.Fatal(err)
		}
		r, err := s.LatestBalanceRefund(ctx, o.Id)
		if err != nil || r.State != want || r.Attempt != cash.Attempt {
			t.Fatal("balance refund", r, err)
		}
		return idx(bo.RefundRealm, r.Id)
	}
	admin := bo.Actor{Realm: bo.Super}
	reviewCash := func(id, decision string) {
		t.Helper()
		if _, err := s.ReviewBalanceRefund(ctx, admin, bo.ReviewRefund{RefundIdx: id, PaymentIdx: cash.PaymentIdx, AmountUSD: amount, Decision: decision, Reason: "reviewed"}); err != nil {
			t.Fatal(err)
		}
	}

	first := applyCash(bo.RefundPending)
	var problem *apperror.Error
	if _, err = s.ApplyTONRefund(ctx, token); !errors.As(err, &problem) || problem.Code != apperror.InsufficientBalance {
		t.Fatal("quote spent reserved funds", err)
	}
	f.check(t, "6.11", amount, 0)
	reviewCash(first, bo.RejectRefund)
	if _, err = s.ApplyTONRefund(ctx, token); err != nil {
		t.Fatal(err)
	}
	cash.Attempt++
	second := applyCash(bo.RefundAwaitingFunds)
	f.check(t, "6.11", "6.11", 0)
	if _, err = s.ReviewTONRefund(ctx, admin, bo.ReviewTONRefund{RefundIdx: v.QuoteIdx, PaymentIdx: v.PaymentIdx, ExpectedState: bo.RefundPending, Decision: bo.RejectRefund, Reason: "cancel before signing"}); err != nil {
		t.Fatal(err)
	}
	if got := applyCash(bo.RefundPending); got != second {
		t.Fatal("funds retry changed the refund", got)
	}
	for range 2 {
		reviewCash(second, bo.Approve)
	}
	// The TON refund was rejected. The merchant statement covers both orders
	// and must contain exactly one debit for the second balance refund.
	f.checkTONAccounting(t, "3.10", "0", 0)
	rows := checkRefundStatement(t, ctx, s, "0", 1)
	for _, row := range rows {
		if row.Kind == bo.StatementRefundDebit && (row.Realm != bo.RefundRealm || idx(row.Realm, row.ReferenceID) != second ||
			row.OrderNo != o.OrderNo || row.Payable.StringFixed(2) != "-"+amount || !row.Available().IsZero()) {
			t.Fatal("debit attributed to the wrong refund", row)
		}
	}
	f.checkCombinedTONCredit(t, false)
	var count int
	if err = f.db.QueryRow("SELECT COUNT(*) FROM merchant_delivery WHERE event_version=2 AND order_id=? AND refund_id IS NOT NULL", o.Id).Scan(&count); err != nil || count != 1 {
		t.Fatal("expected one balance refund notice", count, err)
	}
}
