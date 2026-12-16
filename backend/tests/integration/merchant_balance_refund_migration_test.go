//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
)

func TestMerchantBalanceRefundMigration(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "balance_refund_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(98); err != nil {
		t.Fatal(err)
	}
	seedBaseMerchant(t, db)
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at)
    VALUES(1,'book','Shop','Book',10,15,'balance',?,'https://example.test','paid',UTC_TIMESTAMP(3)+INTERVAL 15 MINUTE)`, strings.Repeat("a", 32))
	mustExec(t, db, "INSERT INTO ledger_voucher(business_type,business_id,action) VALUES('payment',1,'post')")
	mustExec(t, db, "INSERT INTO merchant_balance_payment(id,payer_id,voucher_id,limit_plan_id,amount_usd) VALUES(1,1,1,1,10)")
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(1,10)")
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,1,'https://shop.example/receive')")
	mustExec(t, db, "INSERT INTO merchant_delivery(merchant_id,order_id,order_no,amount_usd,endpoint_version,due_at) VALUES(1,1,'book',10,1,UTC_TIMESTAMP(6))")
	for _, v := range []uint{99, 98, 99} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if err = db.QueryRow("SELECT d.id=1 AND d.order_id=1 AND d.amount_usd=m.balance_usd AND d.state='pending' FROM merchant_delivery d JOIN merchant_payable m USING(merchant_id)").Scan(&ok); err != nil || !ok {
			t.Fatal("lost original payment", err)
		}
	}
	var version int
	if err = db.QueryRow("SELECT event_version FROM merchant_delivery").Scan(&version); err != nil || version != 1 {
		t.Fatal("changed payment version", err)
	}
	mustExec(t, db, "UPDATE merchant_payable SET refund_held_usd=10")
	mustExec(t, db, "INSERT INTO merchant_balance_refund(order_id,attempt,amount_usd,state,reason) VALUES(1,1,10,'pending','review')")
	if err = m.Migrate(98); err == nil || !strings.Contains(err.Error(), "ck_balance_refund_rollback") {
		t.Fatal("unsafe downgrade", err)
	}
	var held bool
	if err = db.QueryRow("SELECT p.refund_held_usd=r.amount_usd AND r.state='pending' FROM merchant_payable p JOIN merchant_order o ON o.merchant_id=p.merchant_id JOIN merchant_balance_refund r ON r.order_id=o.id").Scan(&held); err != nil || !held {
		t.Fatal("lost reservation", err)
	}
}
