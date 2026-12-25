//go:build integration

package integration

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func reviewAdmin(t *testing.T, db *sql.DB, service *bo.Service, ns string) bo.Actor {
	t.Helper()
	codec, err := idcodec.New(strings.Repeat("i", 32), idcodec.User)
	if err != nil {
		t.Fatal(err)
	}
	service.UserIdx = codec
	mustExec(t, db, "INSERT INTO admin_user(email,password_hash,must_change_password) VALUES('admin@example.test','unused',0)")
	if err = testRun.Record("redis", ns+":backoffice:account:admin:1"); err != nil {
		t.Fatal(err)
	}
	return bo.Actor{Realm: bo.Admin, ID: 1, Version: 1}
}

// Replay tests already store verified historical orders and their actual costs.
// Read them before the rollback checks, with no second execution or RPC.
func checkRecoveredUSD(t *testing.T, db *sql.DB, ledger *account.Service, q chainassets.DepositPreview, amount string) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	ns := testRun.Name("redis", "credit_"+q.QuoteIdx[:12])
	svc, err := newMerchantFixtureService(sqlx.NewSqlConnFromDB(db), transaction.New(db), nil, client, ns, ledger, bo.Config{})
	if err != nil {
		t.Fatal(err)
	}
	admin := reviewAdmin(t, db, svc, ns)
	report, err := svc.AdminChainUSD(context.Background(), admin, bo.ReconcileAll, 1)
	if err != nil || report.Count != 1 || report.IssueCount != 0 || len(report.Items) != 1 {
		t.Fatal("recovered credit", err, report)
	}
	if (q.MerchantOrderIdx != "") != (report.Payments == 1) {
		t.Fatal("wrong source", report)
	}
	if l := report.Items[0]; l.QuoteIdx != q.QuoteIdx || l.AssetID != q.AssetID || l.ExpectedUSD != amount || l.PostedUSD != amount || l.LinkedVoucherIdx != l.VoucherIdx {
		t.Fatal("recovered credit source", l)
	}
}

func independentReview(t *testing.T, f *ledgerFixture, name, hash string) (bo.PaymentReview, reviewProbe) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: testenv.RedisAddress, Password: os.Getenv("DEXWALLET_REDIS_PASSWORD")})
	t.Cleanup(func() { client.Close() })
	ns := testRun.Name("redis", name)
	s, err := newMerchantFixtureService(sqlx.NewSqlConnFromDB(f.db), f.tx, nil, client, ns, f.accounts, bo.Config{})
	if err != nil {
		t.Fatal(err)
	}
	admin := reviewAdmin(t, f.db, s, ns)
	ctx := context.Background()
	_, rows, err := s.AdminWorkbench(ctx, admin, bo.WorkPayment, bo.WorkOldest, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.EventIdx != "" && strings.HasPrefix(row.Reference, hash+" / ") {
			target := bo.ReviewTarget{OrderIdx: row.Idx, EventIdx: row.EventIdx}
			r, e := s.AdminPaymentReview(ctx, admin, target)
			if e != nil || r.ReviewSource != 0 || r.ReceiptSignature != hash || r.Principal.Valid || r.Quantity != row.Quantity || r.Asset != row.Asset {
				t.Fatal("unexpected independent receipt", e, r.ReceiptSignature, r.Quantity, r.Asset)
			}
			return r, reviewProbe{s, admin, target}
		}
	}
	t.Fatal("missing independent event", hash, rows)
	return bo.PaymentReview{}, reviewProbe{}
}

func TestAdminWorkbench(t *testing.T) {
	const name = "admin_work"
	ctx, db, ledger, svc, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, svc, testRun.Name("redis", name))
	if _, _, err := svc.AdminWorkbench(ctx, bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}, bo.WorkAll, bo.WorkOldest, 1); err == nil {
		t.Fatal("merchant read platform queue")
	}
	read := func(scope, sort string, page int64) (bo.WorkbenchTotals, []bo.WorkbenchItem) {
		t.Helper()
		stats, rows, e := svc.AdminWorkbench(ctx, admin, scope, sort, page)
		if e != nil || stats.AsOf.IsZero() {
			t.Fatal(stats, e)
		}
		return stats, rows
	}
	if _, rows := read(bo.WorkAll, bo.WorkOldest, 1); len(rows) != 0 {
		t.Fatal("expected empty platform")
	}
	mustExec(t, db, "INSERT INTO user(id) VALUES(1)")
	mustExec(t, db, `INSERT INTO reward_transfer(user_id,request_key,amount,status,risk_decision,risk_version,risk_reason)
     VALUES(1,'pending',2.25,'pending_review','review','v1','manual'),(1,'done',3,'completed','allow','v1','')`)
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,created_at,expires_at)
      WITH RECURSIVE seq AS (SELECT 1 n UNION ALL SELECT n+1 FROM seq WHERE n<52)
      SELECT 1,CONCAT('item-',n),'Shop','Book',12.50,15,'chain',LPAD(n,32,'0'),'https://shop.example',IF(n=52,'closed','processing'),
      TIMESTAMPADD(MINUTE,n,'2026-01-01'),TIMESTAMPADD(MINUTE,n+15,'2026-01-01') FROM seq`)
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	mustExec(t, db, "INSERT INTO merchant_delivery(merchant_id,endpoint_version,state) VALUES(1,1,'attention')")
	stats, rows := read(bo.WorkPayment, bo.WorkOldest, 1)
	if stats.Payment != 51 || stats.Review != 1 || stats.Delivery != 0 || len(rows) != bo.PageSize || rows[0].OrderNo != "item-1" || rows[0].State != bo.WorkOverdue {
		t.Fatal(stats, len(rows))
	}
	_, tail := read(bo.WorkPayment, bo.WorkOldest, 2)
	_, latest := read(bo.WorkPayment, bo.WorkNewest, 1)
	if len(tail) != 1 || tail[0].Idx != latest[0].Idx || tail[0].OrderNo != "item-51" {
		t.Fatal("inconsistent page order", tail)
	}
	_, reviews := read(bo.WorkReview, bo.WorkOldest, 1)
	if len(reviews) != 1 || reviews[0].UserIdx == "" || reviews[0].Amount.Decimal.String() != "2.25" || reviews[0].Reason != "manual" {
		t.Fatal(reviews)
	}
	if _, err := ledger.post(funding(1, 1, "1")); err != nil {
		t.Fatal(err)
	}
	var hold int64
	err := ledger.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var e error
		hold, e = ledger.accounts.Hold(ctx, tx, account.HoldRequest{UserID: 1, BusinessType: account.BusinessCombinedSolPrincipal, BusinessID: 1, Amount: decimal.NewFromInt(1)})
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO merchant_combined_sol_quote(quote_idx,order_id,payer_id,balance_usd,failure_cap_usd,snapshot_json,state,expires_at,reserved_at,principal_hold_id)
        VALUES(REPEAT('a',32),1,1,1,0,'{"AssetID":"solana-devnet:sol"}','reserved_unsigned',UTC_TIMESTAMP(3)+INTERVAL 1 MINUTE,UTC_TIMESTAMP(3),?)`, hold)
	mustExec(t, db, "UPDATE merchant_order SET sol_payer_id=1,combined_attempt_id=1,sol_accepted_at=created_at WHERE id=1")
	_, tracked := read(bo.WorkPayment, bo.WorkOldest, 1)
	if len(tracked) == 0 || tracked[0].UserIdx != reviews[0].UserIdx || tracked[0].Asset != "solana-devnet:sol" {
		t.Fatal("missing payer or reserved asset before signing", tracked)
	}
	if err = resolve(ledger, hold, false, ""); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE merchant_combined_sol_quote SET state='released',released_at=UTC_TIMESTAMP(3) WHERE id=1")
	mustExec(t, db, "UPDATE merchant_order SET state='closed',combined_attempt_id=NULL,sol_payer_id=NULL,sol_accepted_at=NULL")
	// Two independent transfers in one chain transaction for the same checkout.
	mustExec(t, db, `INSERT INTO chain_observed_transaction(network,signature,slot,fee_payer,fee_atoms,fingerprint,evidence_json)
        VALUES('solana-devnet','observed-signature',1,'sender','5000',REPEAT('b',64),'{}')`)
	for i := 1; i <= 2; i++ {
		mustExec(t, db, `INSERT INTO chain_transfer_event(transaction_id,instruction_index,asset_id,program_id,mint,decimals,source_account,source_owner,recipient_account,recipient_owner,amount_atoms)
          VALUES(1,?,'solana-devnet:sol','system','',9,'from','from','to','to','9007199254740993')`, i)
		mustExec(t, db, "INSERT INTO merchant_combined_sol_return(attempt_id,event_id,eligibility) VALUES(1,?,'source_review')", i)
	}
	stats, rows = read(bo.WorkPayment, bo.WorkOldest, 1)
	if stats.Payment != 2 || len(rows) != 2 || rows[0].Idx != rows[1].Idx || rows[0].Reference == rows[1].Reference ||
		rows[0].Quantity != "9007199.254740993" || rows[0].Amount.Valid || rows[0].State != "source_review" {
		t.Fatal("independent receipts", stats, rows)
	}
	for i, row := range rows {
		d, e := svc.AdminPaymentReview(ctx, admin, bo.ReviewTarget{OrderIdx: row.Idx, EventIdx: row.EventIdx})
		if e != nil || d.Position != int64(i+1) || d.Quantity != row.Quantity || d.Sender != "from" || d.Receiver != "to" || d.ReviewSource != 0 || d.Principal.Valid {
			t.Fatal("wrong transfer event", i, e, d.Position, d.Quantity)
		}
	}
}

func TestAdminReviewPages(t *testing.T) {
	const name = "review_pages"
	ctx, db, _, svc, _ := settlementFixture(t, name, false)
	admin := reviewAdmin(t, db, svc, testRun.Name("redis", name))
	if _, _, err := svc.AdminReviews(ctx, bo.Actor{Realm: bo.Merchant, ID: 1, Version: 1}, bo.ReviewHistory, bo.WorkAll, 1); err == nil {
		t.Fatal("merchant read review records")
	}
	mustExec(t, db, "INSERT INTO user(id) VALUES(1)")
	mustExec(t, db, `INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state)
        VALUES(1,1,'solana-devnet','solana-devnet:sol',?,'approved')`, settlementWallet)
	mustExec(t, db, `INSERT INTO reward_transfer (user_id,request_key,amount,status,risk_decision,risk_version,risk_reason,created_at)
        WITH RECURSIVE seq AS (SELECT 1 n UNION ALL SELECT n+1 FROM seq WHERE n<52)
        SELECT 1,CONCAT('review-',n),2.25,IF(n=52,'completed','pending_review'),'review','v1','manual','2026-01-01' FROM seq`)
	mustExec(t, db, `INSERT INTO merchant_sol_settlement
        (merchant_id,address_version,network,asset_id,recipient,sender,amount_usd,usd_per_sol,rate_source,rate_version,net_lamports,fee_cap_lamports,expires_at,state,submitted_at)
        VALUES(1,1,'solana-devnet','solana-devnet:sol',?,'sender',10,100,'test','1',99995000,5000,'2026-02-01','pending','2026-01-01')`, settlementWallet)
	first, more, err := svc.AdminReviews(ctx, admin, bo.ReviewPending, bo.WorkAll, 1)
	if err != nil || len(first) != bo.PageSize || !more {
		t.Fatal(len(first), more, err)
	}
	last, more, err := svc.AdminReviews(ctx, admin, bo.ReviewPending, bo.WorkAll, 2)
	if err != nil || len(last) != 2 || more || last[0].Kind != bo.ReviewReward || last[1].Kind != bo.WorkSettlement || last[1].Recipient != settlementWallet || last[1].MerchantIdx == "" {
		t.Fatal(last, more, err)
	}
	for i, r := range append(first, last[0]) {
		id, e := svc.Decode(bo.RewardTransfer, r.Idx)
		if e != nil || id != int64(i+1) {
			t.Fatal("skipped or repeated row", i, id, e)
		}
	}
	if history, _, e := svc.AdminReviews(ctx, admin, bo.ReviewHistory, bo.WorkAll, 1); e != nil || len(history) != 0 {
		t.Fatal("automatic completion is not a review", history, e)
	}
}
