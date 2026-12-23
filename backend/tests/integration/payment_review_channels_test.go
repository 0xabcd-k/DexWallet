//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
)

type reviewProbe struct {
	svc    *bo.Service
	admin  bo.Actor
	target bo.ReviewTarget
}

func (p reviewProbe) read(t *testing.T) bo.PaymentReview {
	t.Helper()
	detail, err := p.svc.AdminPaymentReview(context.Background(), p.admin, p.target)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func (p reviewProbe) reject(t *testing.T, signature string, revision int64) {
	t.Helper()
	err := p.svc.AssignPaymentReview(context.Background(), p.admin, p.target, signature, revision, paymentreview.Assignment{Owner: "other", MissingEvidence: "receipt", NextCheck: time.Now().Add(time.Hour)})
	var issue *apperror.Error
	if !errors.As(err, &issue) || issue.Code != apperror.Conflict {
		t.Fatal("expected inactive or replaced execution", err)
	}
}

func (p reviewProbe) assign(t *testing.T, signature string) {
	t.Helper()
	ctx := context.Background()
	row := p.read(t)
	if row.ReviewSource == 0 || row.Signature != signature || len(row.History) != 0 {
		t.Fatal("expected fresh review", row.ReviewSource, row.Signature, len(row.History))
	}
	if p.target.EventIdx != "" {
		due, err := p.svc.AdminChannelReviews(ctx, p.admin)
		if err != nil {
			t.Fatal(err)
		}
		network, _, _ := strings.Cut(row.Asset, ":")
		alert := due[network]
		if alert.Count != 1 || alert.EventIdx != p.target.EventIdx || alert.OrderIdx != p.target.OrderIdx || alert.QuoteIdx != "" {
			t.Fatal("wrong independent return alert", alert)
		}
	}
	a := paymentreview.Assignment{Owner: "shift-" + row.ReviewKind, MissingEvidence: "final receipt", NextCheck: time.Now().UTC().Add(time.Hour).Truncate(time.Millisecond)}
	for range 2 {
		if err := p.svc.AssignPaymentReview(ctx, p.admin, p.target, signature, 0, a); err != nil {
			t.Fatal(err)
		}
	}
	row = p.read(t)
	if len(row.History) != 1 || row.History[0].Revision != 1 || row.History[0].OwnerName != a.Owner {
		t.Fatal("handoff replay", row.History)
	}
	_, items, err := p.svc.AdminWorkbench(ctx, p.admin, bo.WorkPayment, bo.WorkOldest, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Idx == p.target.OrderIdx && item.EventIdx == p.target.EventIdx && item.QuoteIdx == p.target.QuoteIdx {
			if item.Asset == "" || item.Asset != row.Asset || item.ReviewOwner != a.Owner || !item.ReviewDueAt.Time.Equal(a.NextCheck) {
				t.Fatal("wrong handoff on workbench", item)
			}
			return
		}
	}
	t.Fatal("missing review on workbench")
}

func TestPaymentReviewChannels(t *testing.T) {
	const name = "review_channels"
	_, db, _, s, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, s, testRun.Name("redis", name))
	mustExec(t, db, "INSERT INTO user(id) VALUES(1)")
	// All three source tables start at id 1. The same revision must be
	// assignable on each channel without mixing their owners or deadlines.
	now := time.Now().UTC().Truncate(time.Millisecond)
	expires := now.Add(-time.Minute)
	accepted := expires.Add(-time.Second)
	sol, base, ton := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	other := strings.Repeat("d", 32)
	probe := func(id int64, quote string) reviewProbe {
		order, e := s.Idx(bo.OrderRealm, id)
		if e != nil {
			t.Fatal(e)
		}
		return reviewProbe{s, admin, bo.ReviewTarget{OrderIdx: order, QuoteIdx: quote}}
	}
	for _, route := range []struct{ idx, asset string }{
		{sol, "solana-devnet:sol"}, {base, "base-sepolia:usdc"}, {ton, "ton-testnet:ton"}, {other, "solana-devnet:sol"},
	} {
		quote := route.idx
		mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,created_at,expires_at)
    VALUES(1,?,'Shop','Book',5,15,'chain',?,'https://shop.example','processing',?,?)`, quote, quote, expires.Add(-15*time.Minute), expires)
		mustExec(t, db, `INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at,confirmed_at)
    VALUES(?,1,JSON_OBJECT('MerchantReviewDelayMS',12500,'AssetID',?),?,?)`, quote, route.asset, expires, accepted)
	}
	solSig, baseTx, tonHash := strings.Repeat("1", 64), "0x"+strings.Repeat("d", 64), strings.Repeat("e", 64)
	mustExec(t, db, "UPDATE merchant_order SET sol_quote_idx=?,sol_payer_id=1,sol_accepted_at=? WHERE id=1", sol, accepted)
	mustExec(t, db, `INSERT INTO sol_deposit_order(quote_idx,order_idx,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at,execution_state,sponsor_policy,tx_signature)
    VALUES(?,?,'unused','hash',100,?,'user',?,'submitted','fixture',?)`, sol, sol, expires, accepted, solSig)
	mustExec(t, db, "UPDATE merchant_order SET base_quote_idx=? WHERE id=2", base)
	mustExec(t, db, "INSERT INTO merchant_base_payment(quote_idx,order_id,payer_id,accepted_at) VALUES(?,2,1,?)", base, accepted)
	mustExec(t, db, `INSERT INTO base_deposit_order(quote_idx,user_signature,accepted_at,state,sponsor,sponsor_nonce,signed_wire,tx_hash)
    VALUES(?,'u',?,'signed','platform',1,'unused',?)`, base, accepted, baseTx)
	mustExec(t, db, "UPDATE merchant_order SET ton_quote_idx=? WHERE id=3", ton)
	mustExec(t, db, `INSERT INTO merchant_ton_fee_quote(quote_idx,order_id,payer_id,snapshot_json,reserved_at,accepted_at,expires_at)
    VALUES(?,3,1,'{"Execution":{"AssetID":"ton-testnet:ton","MerchantReviewDelayMS":3600000}}',?,?,?)`, ton, accepted, accepted, expires)
	mustExec(t, db, `INSERT INTO ton_deposit_order(quote_idx,auth_hash,user_signature,order_signature,accepted_at,state,platform_signature,dispatch_hash)
    VALUES(?,'a','u','o',?,'review','p',?)`, ton, accepted, tonHash)
	solProbe, baseProbe, tonProbe := probe(1, sol), probe(2, base), probe(3, ton)
	if r := tonProbe.read(t); r.ReviewSource != 0 || !r.ReviewAfter.Time.Equal(expires.Add(time.Hour)) {
		t.Fatal("early TON review", r.ReviewAfter, r.ReviewSource)
	}
	tonProbe.reject(t, tonHash, 0)
	if r := baseProbe.read(t); !r.ReviewAfter.Time.Equal(expires.Add(12500 * time.Millisecond)) {
		t.Fatal("Base interval", r.ReviewAfter)
	}
	ctx := context.Background()
	for _, realm := range []bo.Realm{bo.Merchant, bo.Super} {
		if _, err := s.AdminChannelReviews(ctx, bo.Actor{Realm: realm, ID: 1, Version: 1}); err == nil {
			t.Fatal("unauthorized channel review", realm)
		}
	}
	due := func() map[string]bo.ChannelReview {
		t.Helper()
		rows, err := s.AdminChannelReviews(ctx, admin)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := due(); len(rows) != 2 || rows[chainassets.SolanaDevnet].OrderIdx != solProbe.target.OrderIdx || rows[chainassets.BaseSepolia].QuoteIdx != base || !rows[chainassets.SolanaDevnet].OldestDueAt.Equal(expires) {
		t.Fatal("wrong due payment, or early TON alert", rows)
	}
	solProbe.assign(t, solSig)
	baseProbe.assign(t, baseTx)
	// Move this fixture's entire quote window to the past without waiting.
	mustExec(t, db, "UPDATE merchant_ton_fee_quote SET reserved_at=reserved_at-INTERVAL 2 HOUR,accepted_at=accepted_at-INTERVAL 2 HOUR,expires_at=expires_at-INTERVAL 2 HOUR")
	if rows := due(); len(rows) != 1 || rows[chainassets.TONTestnet].Count != 1 || rows[chainassets.TONTestnet].QuoteIdx != ton {
		t.Fatal("scheduled assignments still alerted or missed due TON", rows)
	}
	tonProbe.assign(t, tonHash)
	if rows := due(); len(rows) != 0 {
		t.Fatal("future follow-ups still due", rows)
	}
	mustExec(t, db, "UPDATE merchant_sol_evidence_review SET created_at=UTC_TIMESTAMP(3)-INTERVAL 2 MINUTE,next_check_at=UTC_TIMESTAMP(3)-INTERVAL 1 MINUTE WHERE attempt_kind<>?", paymentreview.Payment)
	if rows := due(); len(rows) != 2 {
		t.Fatal("follow-ups did not reactivate", rows)
	}
	mustExec(t, db, "UPDATE base_deposit_order SET state='review',actual_fee_wei='100',finalized_height=123")
	mustExec(t, db, "UPDATE ton_deposit_order SET execution_failed=1")
	if rows := due(); len(rows) != 0 {
		t.Fatal("resolved transactions still due", rows)
	}
	// Two open payments on one network. The original one only became due
	// recently, so a newer order with an earlier deadline must be linked first.
	mustExec(t, db, "UPDATE merchant_sol_evidence_review SET created_at=UTC_TIMESTAMP(3)-INTERVAL 2 MINUTE,next_check_at=UTC_TIMESTAMP(3)-INTERVAL 10 SECOND WHERE attempt_kind=?", paymentreview.Payment)
	mustExec(t, db, "UPDATE merchant_order SET sol_quote_idx=?,sol_payer_id=1,sol_accepted_at=? WHERE id=4", other, accepted)
	mustExec(t, db, `INSERT INTO sol_deposit_order(quote_idx,order_idx,message_base64,message_sha256,last_valid_height,review_after,user_signature,accepted_at,execution_state,sponsor_policy,tx_signature)
    VALUES(?,?,'unused','hash2',100,?,'other',?,'submitted','fixture',?)`, other, other, expires, accepted, strings.Repeat("2", 64))
	if row := due()[chainassets.SolanaDevnet]; row.Count != 2 || row.QuoteIdx != other || row.OrderIdx != probe(4, other).target.OrderIdx {
		t.Fatal("expected oldest due payment on network", row)
	}
	baseProbe.reject(t, baseTx, 1)
	tonProbe.reject(t, tonHash, 1)
	for _, p := range []reviewProbe{baseProbe, tonProbe} {
		r := p.read(t)
		if r.ReviewSource != 0 || len(r.History) != 1 {
			t.Fatal("terminal evidence or history lost", r.ReviewSource, len(r.History))
		}
	}
}

func TestPaymentReviewChannelsMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "review_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	migrate := func(v uint) {
		t.Helper()
		if e := m.Migrate(v); e != nil {
			t.Fatal(e)
		}
	}
	migrate(127)
	const insert = `INSERT INTO merchant_sol_evidence_review(attempt_kind,source_id,signature,revision,operator_name,owner_name,missing_evidence,next_check_at)
 VALUES(?,1,?,1,'shift','team','receipt',UTC_TIMESTAMP(3)+INTERVAL 1 HOUR)`
	mustExec(t, db, insert, "payment", "existing")
	migrate(128)
	migrate(127)
	migrate(128)
	mustExec(t, db, insert, "ton_refund", "first")
	mustExec(t, db, insert, "ton_refund", "replacement")
	if err = m.Migrate(127); err == nil {
		t.Fatal("downgrade lost cross-channel history")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_sol_evidence_review").Scan(&count); err != nil || count != 3 {
		t.Fatal("history lost on upgrade or refused downgrade", count, err)
	}
}

func TestExceptionReviewMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "case_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	migrate := func(v uint) {
		t.Helper()
		if e := m.Migrate(v); e != nil {
			t.Fatal(e)
		}
	}
	migrate(129)
	const insert = `INSERT INTO merchant_sol_evidence_review(attempt_kind,source_id,signature,revision,operator_name,owner_name,missing_evidence,next_check_at)
 VALUES(?,1,?,1,'shift','team','receipt',UTC_TIMESTAMP(3)+INTERVAL 1 HOUR)`
	mustExec(t, db, insert, "payment", "existing")
	migrate(130)
	migrate(129)
	migrate(130)
	mustExec(t, db, insert, "receipt", "first")
	if err = m.Migrate(129); err == nil {
		t.Fatal("downgrade permitted exceptional receipt history")
	}
	var n int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_sol_evidence_review").Scan(&n); err != nil || n != 2 {
		t.Fatal("failed downgrade lost evidence", n, err)
	}
}
