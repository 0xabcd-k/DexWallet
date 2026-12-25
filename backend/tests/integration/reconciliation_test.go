//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func checkBalanced(t *testing.T, ctx context.Context, s *bo.Service, admin bo.Actor) bo.ReconciliationTotals {
	t.Helper()
	totals, issues, err := s.AdminReconciliation(ctx, admin, bo.ReconcileAll, 1)
	if err != nil || totals.AsOf.IsZero() || totals.User+totals.Merchant+totals.Document+totals.Voucher != 0 || len(issues) > 0 {
		t.Fatal("unexpected USD differences", err, totals, issues)
	}
	return totals
}

func checkCreditTotals(t *testing.T, ctx context.Context, s *bo.Service, admin bo.Actor, available, held, payable string) {
	t.Helper()
	got := checkBalanced(t, ctx, s, admin)
	if got.Available.StringFixed(2) != available || got.Held.StringFixed(2) != held || got.Payable.StringFixed(2) != payable {
		t.Fatalf("unexpected reconciled USD totals %+v, want available %s held %s payable %s", got, available, held, payable)
	}
}

func checkCreditEvidence(t *testing.T, ctx context.Context, s *bo.Service, admin bo.Actor, kind, owner, voucher, amount string) bo.ReconciliationLine {
	t.Helper()
	lines, more, err := s.AdminReconciliationEvidence(ctx, admin, kind, owner, 1)
	if err != nil || more || len(lines) != 1 {
		t.Fatal("expected one credit entry", kind, lines, more, err)
	}
	idx, err := s.Idx(bo.VoucherRealm, lines[0].VoucherID)
	if err != nil || idx != voucher || lines[0].Amount.StringFixed(2) != amount {
		t.Fatal("credit entry differs from receipt", kind, lines[0], idx, voucher, amount, err)
	}
	return lines[0]
}

func TestAdminReconciliation(t *testing.T) {
	const name = "usd_check"
	ctx, db, f, s, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	for _, realm := range []bo.Realm{bo.Merchant, bo.Super} {
		a := bo.Actor{Realm: realm, ID: 1, Version: 1}
		if _, _, e := s.AdminReconciliation(ctx, a, bo.ReconcileAll, 1); e == nil {
			t.Fatal("unauthorized report")
		}
		if _, _, e := s.AdminReconciliationEvidence(ctx, a, bo.ReconcileVoucher, "1", 1); e == nil {
			t.Fatal("unauthorized evidence")
		}
	}
	checkBalanced(t, ctx, s, admin)
	seedSettlementPayable(t, ctx, db, f, s, chainassets.SolanaDevnetSOL, settlementWallet)
	mustExec(t, db, "INSERT INTO user(id) VALUES (2)")
	if _, err := f.post(funding(2, 2, "9007199254740993.01")); err != nil {
		t.Fatal(err)
	}
	if err := f.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		_, err := f.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessWithdrawal, BusinessID: 1, Amount: decimal.NewFromInt(1)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got := checkBalanced(t, ctx, s, admin)
	if got.Available.StringFixed(2) != "9007199254740994.51" || got.Held.StringFixed(2) != "1.00" || got.Payable.StringFixed(2) != "12.50" {
		t.Fatal(got)
	}
	idx := func(r bo.Realm, id int64) string {
		t.Helper()
		v, err := s.Idx(r, id)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	evidence := func(k, ref string, n int) []bo.ReconciliationLine {
		t.Helper()
		rows, more, err := s.AdminReconciliationEvidence(ctx, admin, k, ref, 1)
		if err != nil || len(rows) != n || more {
			t.Fatal(k, rows, more, err)
		}
		return rows
	}
	user := idx(bo.Product, 1)
	merchant := idx(bo.MerchantProfile, 1)
	if r := evidence(bo.ReconcileHolds, user, 1)[0]; r.BusinessType != string(account.BusinessWithdrawal) || r.VoucherID == 0 || r.Amount.String() != "1" {
		t.Fatal(r)
	}
	evidence(bo.ReconcileHeld, user, 1)
	evidence(bo.ReconcileAvailable, user, 3)
	if r := evidence(bo.ReconcilePayable, merchant, 1)[0]; r.OrderNo != "book" || r.Amount.String() != "12.5" {
		t.Fatal(r)
	}
	// Equal and opposite drift must survive aggregation. Points are outside USD.
	mustExec(t, db, "UPDATE user_account SET balance=balance+IF(user_id=1,0.01,-0.01)")
	mustExec(t, db, "INSERT INTO user_account(user_id,kind,balance) VALUES (1,?,1),(2,?,0.25)", am.KindTaskPoints, am.KindRewardUSD)
	mustExec(t, db, "UPDATE account_hold SET amount=0.99")
	mustExec(t, db, "UPDATE merchant_payable SET balance_usd=12.49,refund_held_usd=1,settlement_held_usd=2")
	mustExec(t, db, "UPDATE merchant_order SET amount_usd=12.51")
	stats, rows, err := s.AdminReconciliation(ctx, admin, bo.ReconcileAll, 1)
	if err != nil || stats.User != 4 || stats.Merchant != 3 || stats.Document != 1 || stats.Voucher != 0 || len(rows) != 8 || !got.Available.Equal(stats.Available) {
		t.Fatal(stats, rows, err)
	}
	_, docs, err := s.AdminReconciliation(ctx, admin, bo.ReconcileDocument, 1)
	if err != nil || len(docs) != 1 || docs[0].OrderNo != "book" || docs[0].MerchantIdx != merchant || docs[0].Idx != idx(bo.OrderRealm, 1) || docs[0].Recorded.Sub(docs[0].Expected).String() != "-0.01" {
		t.Fatal(docs, err)
	}
	evidence(docs[0].Kind, docs[0].Idx, 2)
	// The voucher still exists, but its merchant credit no longer has a source.
	mustExec(t, db, "UPDATE ledger_voucher SET business_id=999 WHERE business_type=?", account.BusinessPayment)
	mustExec(t, db, "UPDATE ledger_entry SET amount=12.49 WHERE system_code=?", account.SystemMerchantPayable)
	stats, rows, err = s.AdminReconciliation(ctx, admin, bo.ReconcileVoucher, 1)
	if err != nil || stats.Voucher != 2 || len(rows) != 2 || rows[0].Idx != rows[1].Idx || rows[0].Kind == rows[1].Kind {
		t.Fatal(rows, stats, err)
	}
	evidence(bo.ReconcileVoucher, rows[0].Idx, 2)
	stats, rows, err = s.AdminReconciliation(ctx, admin, bo.ReconcileVoucher, 2)
	if err != nil || len(rows) != 0 || stats.Voucher != 2 {
		t.Fatal(stats, rows, err)
	}
}
