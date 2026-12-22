//go:build integration

package integration

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	bm "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/mr-tron/base58"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func reviewQueue(t *testing.T, ctx context.Context, s *paymentreview.Service, owner string, due bool, want int) []paymentreview.Item {
	t.Helper()
	rows, err := s.List(ctx, paymentreview.Filter{Limit: 50, Owner: owner, DueOnly: due})
	if err != nil || len(rows) != want {
		t.Fatalf("queue owner=%q due=%t: got %v, want %d: %v", owner, due, rows, want, err)
	}
	return rows
}

func TestCombinedSolPaymentReview(t *testing.T) {
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_queue", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		q := f.acceptCombined(t, ctx)
		conn := sqlx.NewSqlConnFromDB(f.db)
		s := paymentreview.New(conn, f.tx)
		terms, err := q.MerchantSolPayment()
		if err != nil {
			t.Fatal(err)
		}
		w, err := deposit.NewSolExecution(conn, f.chain, q.QuoteIdx, terms.Terms, f.sponsor)
		if err != nil {
			t.Fatal(err)
		}
		o, err := w.Step(ctx)
		if err != nil || o.ExecutionState != deposit.SolSigned {
			t.Fatal("sign", err)
		}
		reviewQueue(t, ctx, s, "", false, 0)
		mustExec(t, f.db, "UPDATE sol_deposit_order SET review_after=UTC_TIMESTAMP(3)-INTERVAL 1 SECOND WHERE id=?", o.Id)
		admin := reviewAdmin(t, f.db, f.service, f.ns)
		target := bo.ReviewTarget{OrderIdx: q.MerchantOrderIdx, QuoteIdx: q.QuoteIdx}
		if _, e := f.service.AdminPaymentReview(ctx, bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}, target); e == nil {
			t.Fatal("merchant read platform review")
		}
		if _, e := f.service.AdminPaymentReview(ctx, admin, bo.ReviewTarget{OrderIdx: q.MerchantOrderIdx, QuoteIdx: strings.Repeat("f", 32)}); e == nil {
			t.Fatal("wrong attempt")
		}
		archive := &combinedArchive{}
		check := func() error {
			_, e := deposit.CheckCombinedSolExpiry(ctx, conn, f.tx, archive, q.QuoteIdx, q.MerchantOrderIdx, 0)
			return e
		}
		if err = check(); err != nil {
			t.Fatal(err)
		}
		archive.gap = true
		if err = check(); err == nil {
			t.Fatal("archive unexpectedly complete")
		}
		item := reviewQueue(t, ctx, s, "", true, 1)[0]
		if item.Kind != paymentreview.Payment || item.SourceID != o.Id || item.Signature != o.TxSignature.String || item.Revision != 0 || item.CheckedSlot == 0 || item.OrderIdx != q.MerchantOrderIdx || item.QuoteIdx != q.QuoteIdx {
			t.Fatal("unassigned original", item)
		}
		key := paymentreview.Key{Kind: item.Kind, SourceID: item.SourceID, Signature: item.Signature}
		a := paymentreview.Assignment{Owner: "甲", Operator: "值班人", MissingEvidence: "缺少下一页最终区块", NextCheck: time.Now().UTC().Add(time.Hour)}
		detail, err := f.service.AdminPaymentReview(ctx, admin, target)
		if err != nil || detail.ReviewSource != o.Id || detail.Signature != item.Signature || detail.CheckedSlot != item.CheckedSlot || detail.Terms.PayQuantity != q.PayQuantity || detail.Principal.Decimal.StringFixed(2) != q.CombinedBalanceUSD || detail.Failure.Decimal.StringFixed(2) != q.SolFailureFeeCapUSD || len(detail.History) != 0 {
			t.Fatal("payment review", err, detail.ReviewSource, detail.Signature, detail.CheckedSlot, detail.Terms.PayQuantity, detail.Principal)
		}
		wrong := key
		wrong.Signature = base58.Encode(ed25519.Sign(f.payer, []byte("another transaction")))
		if err = s.Assign(ctx, wrong, 0, a); !errors.Is(err, paymentreview.ErrInactive) {
			t.Fatal("wrong signature", err)
		}
		incomplete := a
		incomplete.MissingEvidence = "  "
		if err = s.Assign(ctx, key, 0, incomplete); err == nil {
			t.Fatal("assignment without evidence gap")
		}
		past := a
		past.NextCheck = time.Now().Add(-time.Minute)
		if err = s.Assign(ctx, key, 0, past); err == nil {
			t.Fatal("assigned a past follow-up")
		}
		mustExec(t, f.db, `ALTER TABLE backoffice_audit ADD CONSTRAINT test_review_audit
            CHECK(action <> 'assign_payment_review' OR result <> 'success')`)
		if e := f.service.AssignPaymentReview(ctx, admin, target, key.Signature, 0, a); e == nil {
			t.Fatal("handoff committed without a success audit")
		}
		mustExec(t, f.db, "ALTER TABLE backoffice_audit DROP CHECK test_review_audit")
		if notes, e := s.History(ctx, key); e != nil || len(notes) != 0 {
			t.Fatal("handoff survived failed audit", e, notes)
		}
		results := make(chan error, 2)
		for _, owner := range []string{"甲", "乙"} {
			b := a
			b.Owner = owner
			go func() { results <- f.service.AssignPaymentReview(ctx, admin, target, key.Signature, 0, b) }()
		}
		var wrote, conflict int
		for range 2 {
			err = <-results
			switch {
			case err == nil:
				wrote++
			case errors.Is(err, paymentreview.ErrRevision):
				conflict++
			default:
				t.Fatal(err)
			}
		}
		if wrote != 1 || conflict != 1 {
			t.Fatal("concurrent ownership", wrote, conflict)
		}
		h, err := s.History(ctx, key)
		if err != nil || len(h) != 1 {
			t.Fatal(h, err)
		}
		a.Owner = h[0].OwnerName
		if err = f.service.AssignPaymentReview(ctx, admin, target, key.Signature, 0, a); err != nil {
			t.Fatal("same request replay", err)
		}
		adminIdx, _ := f.service.Idx(bo.Admin, admin.ID)
		var audits int
		if e := f.db.QueryRow("SELECT COUNT(*) FROM backoffice_audit WHERE action='assign_payment_review' AND result='success'").Scan(&audits); e != nil || audits != 1 || h[0].OperatorName != adminIdx {
			t.Fatal("operator or replayed audit", e, audits, h)
		}
		_, rows, e := f.service.AdminWorkbench(ctx, admin, bo.WorkPayment, bo.WorkOldest, 1)
		if e != nil || len(rows) != 1 || rows[0].ReviewOwner != a.Owner || rows[0].QuoteIdx != target.QuoteIdx || !rows[0].ReviewDueAt.Time.Equal(h[0].NextCheckAt) {
			t.Fatal("workbench after assignment", rows, e)
		}
		reviewQueue(t, ctx, s, "", true, 0)
		reviewQueue(t, ctx, s, a.Owner, false, 1)
		// Move the recorded schedule into the past, without waiting on wall time.
		mustExec(t, f.db, "UPDATE merchant_sol_evidence_review SET created_at=UTC_TIMESTAMP(3)-INTERVAL 2 HOUR,next_check_at=UTC_TIMESTAMP(3)-INTERVAL 1 HOUR WHERE id=?", h[0].Id)
		reviewQueue(t, ctx, s, a.Owner, true, 1)
		a.Owner = "归档组"
		a.MissingEvidence = "核对另一节点同一签名窗口"
		if err = s.Assign(ctx, key, 1, a); err != nil {
			t.Fatal(err)
		}
		after := reviewQueue(t, ctx, s, a.Owner, false, 1)[0]
		if after.Revision != 2 || after.MissingEvidence != a.MissingEvidence {
			t.Fatal(after)
		}
		detail, err = f.service.AdminPaymentReview(ctx, admin, target)
		if err != nil || len(detail.History) != 2 || detail.History[1].OwnerName != a.Owner {
			t.Fatal("CLI reassignment missing", err, detail.History)
		}
		var held bool
		if err = f.db.QueryRow("SELECT balance=0.98 AND held_balance=0.02 AND (SELECT COUNT(*) FROM merchant_payable)=0 FROM user_account WHERE user_id=1 AND kind='usd_balance'").Scan(&held); err != nil || !held {
			t.Fatal("assignment moved funds", err)
		}
		archive.gap = false
		if err = check(); err != nil {
			t.Fatal(err)
		}
		reviewQueue(t, ctx, s, "", false, 0)
		if err = s.Assign(ctx, key, 2, a); !errors.Is(err, paymentreview.ErrInactive) {
			t.Fatal("assigned proven original", err)
		}
		detail, err = f.service.AdminPaymentReview(ctx, admin, target)
		if err != nil || detail.ReviewSource != 0 || detail.Execution != deposit.SolExpiredUnpaid || len(detail.History) != 2 {
			t.Fatal("proven payment should be read-only until settlement", err, detail.Execution, len(detail.History))
		}
		if err = f.service.AssignPaymentReview(ctx, admin, target, item.Signature, 2, a); !errors.Is(err, paymentreview.ErrInactive) {
			t.Fatal("assigned after proof", err)
		}
		h, err = s.History(ctx, key)
		if err != nil || len(h) != 2 || h[1].OwnerName != a.Owner {
			t.Fatal("lost handoff", err)
		}
		// Read archived history through the actual development operations command.
		cfg, err := testenv.AdminConfig()
		if err != nil {
			t.Fatal(err)
		}
		if err = f.db.QueryRow("SELECT DATABASE()").Scan(&cfg.DBName); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, "go", "run", "./tools/combined_sol_review_devnet", "-action", "history", "-kind", key.Kind, "-source-id", fmt.Sprint(key.SourceID), "-signature", key.Signature)
		cmd.Dir = "../.."
		cmd.Env = append(os.Environ(), "DEXWALLET_MYSQL_DSN="+cfg.FormatDSN())
		if out, e := cmd.CombinedOutput(); e != nil || !strings.Contains(string(out), a.MissingEvidence) {
			t.Fatalf("CLI history: %v %s", e, out)
		}
	})
}

func TestCombinedSolRefundReview(t *testing.T) {
	withMerchantSolFixture(t, false, false, chainassets.SolanaDevnetSOL, "_rqueue", func(f merchantSolFixture, t *testing.T, ctx context.Context, _ int) {
		k, r, chain, node := signedRecoveryCase(t, ctx, f, refundBlock{refundTestHash, 850, 500}, solreturn.Cumulative)
		s := paymentreview.New(sqlx.NewSqlConnFromDB(f.db), f.tx)
		refunds := f.service.CombinedSolReturns()
		reviewQueue(t, ctx, s, "", false, 0)
		age := func(id int64) {
			mustExec(t, f.db, "UPDATE solana_payout SET created_at=UTC_TIMESTAMP(6)-INTERVAL 2 HOUR WHERE id=?", id)
		}
		age(r.PayoutId.Int64)
		row := reviewQueue(t, ctx, s, "", true, 1)[0]
		if row.Kind != paymentreview.Refund || row.Signature != r.PayoutSignature.String || row.IncomingSignature != k.Signature || row.Instruction != k.Instruction {
			t.Fatal("refund and incoming event", row)
		}
		key := paymentreview.Key{Kind: row.Kind, SourceID: row.SourceID, Signature: row.Signature}
		a := paymentreview.Assignment{Owner: "refund", Operator: "shift", MissingEvidence: "original refund receipt", NextCheck: time.Now().Add(time.Hour)}
		if err := s.Assign(ctx, key, 0, a); err != nil {
			t.Fatal(err)
		}
		admin := reviewAdmin(t, f.db, f.service, f.ns)
		_, rows, e := f.service.AdminWorkbench(ctx, admin, bo.WorkPayment, bo.WorkOldest, 1)
		if e != nil || len(rows) != 1 || rows[0].EventIdx == "" || rows[0].ReviewOwner != a.Owner {
			t.Fatal("receipt on workbench", e, rows)
		}
		target := bo.ReviewTarget{OrderIdx: rows[0].Idx, EventIdx: rows[0].EventIdx}
		detail, e := f.service.AdminPaymentReview(ctx, admin, target)
		if e != nil || detail.ReceiptSignature != k.Signature || detail.Signature != row.Signature || len(detail.History) != 1 || detail.Quantity == "" || detail.ReturnFee.Decimal.IsZero() {
			t.Fatal("wrong incoming or payout", e, detail.Signature, detail.Quantity, detail.ReturnFee)
		}
		node.failedSig.Store(key.Signature)
		if _, attempt, e := refunds.Check(ctx, chain, k, key.Signature, 0); e != nil || attempt.Outcome != solreturn.FinalFailure {
			t.Fatal("final failure", e)
		}
		reviewQueue(t, ctx, s, "", false, 0)
		node.block.Store(refundBlock{refundHash(1100), 1100, 850})
		node.fee.Store(5000)
		next, err := refunds.Retry(ctx, chain, k, key.Signature, solreturn.RetryDecision{Bearer: bm.CombinedReturnPayer, Operator: "auditor", Reason: "verified ordinary failure"}, f.sponsor, solreturn.Limits{Fee: 10000})
		if err != nil {
			t.Fatal(err)
		}
		reviewQueue(t, ctx, s, "", false, 0)
		age(next.PayoutId.Int64)
		newItem := reviewQueue(t, ctx, s, "", true, 1)[0]
		if newItem.Signature == key.Signature || newItem.Revision != 0 || newItem.Owner != "" || newItem.IncomingSignature != row.IncomingSignature || next.FeeHoldId != r.FeeHoldId {
			t.Fatal("replacement inherited old review or new funding", newItem)
		}
		if err = f.service.AssignPaymentReview(ctx, admin, target, key.Signature, 0, a); !errors.Is(err, paymentreview.ErrInactive) {
			t.Fatal("admin stale signature", err)
		}
		detail, e = f.service.AdminPaymentReview(ctx, admin, target)
		if e != nil || len(detail.History) != 0 || detail.Signature != newItem.Signature {
			t.Fatal("replacement history", detail.History, e)
		}
		if e = f.service.AssignPaymentReview(ctx, admin, target, newItem.Signature, 0, a); e != nil {
			t.Fatal("new payout assignment", e)
		}
		if err = s.Assign(ctx, key, 1, a); !errors.Is(err, paymentreview.ErrInactive) {
			t.Fatal("stale assignment", err)
		}
		if _, err = refunds.Step(ctx, chain, k); !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Fatal("lost replacement acknowledgement", err)
		}
		got, _, err := refunds.Check(ctx, chain, k, newItem.Signature, 0)
		if err != nil || !got.ReturnedAt.Valid || got.ChargedUsd.Decimal.StringFixed(2) != "0.03" {
			t.Fatal("verified replacement settlement", err)
		}
		reviewQueue(t, ctx, s, "", false, 0)

	})
}

func TestCombinedSolReviewMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "review_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, v := range []uint{89, 90, 89, 90} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, `INSERT INTO merchant_sol_evidence_review(attempt_kind,source_id,signature,revision,operator_name,owner_name,missing_evidence,next_check_at)
 VALUES('payment',1,'sample',1,'shift','reviewer','final receipt',UTC_TIMESTAMP(3)+INTERVAL 1 HOUR)`)
	if err = m.Migrate(89); err == nil || !strings.Contains(err.Error(), "sol_review_history_guard") {
		t.Fatal("downgrade discarded history", err)
	}
}
