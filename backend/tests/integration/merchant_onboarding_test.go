//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/migration"
)

func TestMerchantOnboardingMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "merchant_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(64); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('existing@example.com','unused')")
	for _, version := range []uint{65, 64, 65} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	_, _, full, err := testRun.NewDatabase(ctx, "merchant_ddl")
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	for _, file := range []string{"tables.sql", "constraints.sql"} {
		raw, err := os.ReadFile("../../manifest/sql/ddl/backoffice/" + file)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, full, string(raw))
	}
	for _, table := range []string{"merchant_enterprise", "merchant_profile", "merchant_application"} {
		var name, a, b string
		if err := db.QueryRow("SHOW CREATE TABLE "+table).Scan(&name, &a); err != nil {
			t.Fatal(err)
		}
		if err := full.QueryRow("SHOW CREATE TABLE "+table).Scan(&name, &b); err != nil || a != b {
			t.Fatal("full DDL differs from migration", table, err)
		}
	}
	var bindings int
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_enterprise").Scan(&bindings); err != nil || bindings != 0 {
		t.Fatal("existing login was bound automatically", bindings, err)
	}
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) SELECT id FROM merchant_user WHERE email='existing@example.com'")
	if err = m.Migrate(64); err == nil {
		t.Fatal("rollback erased a binding")
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM merchant_enterprise").Scan(&bindings); err != nil || bindings != 1 {
		t.Fatal("binding lost after guarded rollback", bindings, err)
	}
}

func TestSettlementAddressMigration(t *testing.T) {
	checkMerchantVersionMigration(t, 66, "merchant_settlement_address", "INSERT INTO merchant_settlement_address(merchant_id,version,network,asset_id,address,state) VALUES(1,1,'base-sepolia','base-sepolia:eth','0x1111111111111111111111111111111111111111','approved')", "version=1 AND state='approved'")
}

func TestMerchantCredentialMigration(t *testing.T) {
	checkMerchantVersionMigration(t, 67, "merchant_api_credential", "INSERT INTO merchant_api_credential(merchant_id,version,public_key) VALUES(1,1,NULL)", "version=1 AND public_key IS NULL")
}

func TestMerchantOrderMigration(t *testing.T) {
	checkMerchantVersionMigration(t, 68, "merchant_order", `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,created_at,expires_at) VALUES(1,'fixture','Shop','Item',1,15,'balance','0123456789abcdef0123456789abcdef','https://example.test','open',NOW(),TIMESTAMPADD(MINUTE,15,NOW()))`, "order_no='fixture' AND amount_usd=1")
}

func checkMerchantVersionMigration(t *testing.T, version uint, tableName, insert, predicate string) {
	t.Helper()
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, fmt.Sprintf("merchant_v%d_up", version))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(version - 1); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('old@example.com','unused')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	for _, v := range []uint{version, version - 1, version} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
	}
	_, _, full, err := testRun.NewDatabase(ctx, fmt.Sprintf("merchant_v%d_ddl", version))
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	for _, f := range []string{"tables.sql", "constraints.sql"} {
		raw, err := os.ReadFile("../../manifest/sql/ddl/backoffice/" + f)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, full, string(raw))
	}
	var table, fromMigration, fromDDL string
	if err = db.QueryRow("SHOW CREATE TABLE "+tableName).Scan(&table, &fromMigration); err != nil {
		t.Fatal(err)
	}
	if err = full.QueryRow("SHOW CREATE TABLE "+tableName).Scan(&table, &fromDDL); err != nil || fromMigration != fromDDL {
		t.Fatal("schema mismatch", err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM " + tableName).Scan(&count); err != nil || count != 0 {
		t.Fatal("unexpected automatic setup", count, err)
	}
	mustExec(t, db, insert)
	if err = m.Migrate(version - 1); err == nil {
		t.Fatal("rollback erased merchant history")
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM " + tableName + " WHERE merchant_id=1 AND " + predicate).Scan(&count); err != nil || count != 1 {
		t.Fatal("lost merchant version", count, err)
	}
}
