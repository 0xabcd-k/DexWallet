//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
)

func TestMerchantWebhookRollbackGuard(t *testing.T) {
	name, dsn, db, err := testRun.NewDatabase(context.Background(), "merchant_webhook_guard")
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
	mustExec(t, db, "INSERT INTO merchant_webhook(merchant_id,version,endpoint) VALUES(1,2,'')")
	mustExec(t, db, "INSERT INTO merchant_delivery(merchant_id,endpoint_version,state,attempts,round_attempts) VALUES(1,1,'attention',1,1)")
	mustExec(t, db, "INSERT INTO merchant_delivery_attempt(delivery_id,attempt,endpoint_version,outcome,finished_at) VALUES(1,1,1,'endpoint_changed',UTC_TIMESTAMP(6))")
	if err = m.Migrate(97); err == nil || !strings.Contains(err.Error(), "ck_webhook_rollback") {
		t.Fatal("unsafe downgrade", err)
	}
	var outcome string
	if err = db.QueryRow("SELECT a.outcome FROM merchant_delivery_attempt a JOIN merchant_delivery d ON d.id=a.delivery_id JOIN merchant_webhook w ON w.merchant_id=d.merchant_id").Scan(&outcome); err != nil || outcome != "endpoint_changed" {
		t.Fatal("delivery history was lost", err)
	}
}
