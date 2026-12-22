//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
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
	loadMerchantDDL(t, full)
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
	loadMerchantDDL(t, full)
	// Compare against the current schema, including later constraints on merchant orders.
	if err = m.Migrate(businessSchemaVersion); err != nil {
		t.Fatal(err)
	}

	var table, fromMigration, fromDDL string
	if err = db.QueryRow("SHOW CREATE TABLE "+tableName).Scan(&table, &fromMigration); err != nil {
		t.Fatal(err)
	}
	if err = full.QueryRow("SHOW CREATE TABLE "+tableName).Scan(&table, &fromDDL); err != nil || fromMigration != fromDDL {
		t.Fatalf("schema mismatch %v\nmigrated\n%s\ndeclared\n%s", err, fromMigration, fromDDL)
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

func loadMerchantDDL(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, file := range []string{"user/tables.sql", "account/tables.sql", "transfer/tables.sql", "deposit/tables.sql", "chainreceipt/tables.sql", "chainsend/tables.sql", "backoffice/tables.sql", "backoffice/constraints.sql"} {
		raw, err := os.ReadFile("../../manifest/sql/ddl/" + file)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, string(raw))
	}
}

func TestMerchantCheckoutReturnMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "checkout_return_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(126); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('upgrade@example.com','old')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,'old','Shop','Book',5,15,'balance','0123456789abcdef0123456789abcdef','https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`)
	for _, v := range []uint{127, 126, 127} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, "INSERT INTO merchant_checkout_return(merchant_id,version,target_url) VALUES(1,1,'https://shop.example/receipt')")
	var version int64
	if err = db.QueryRow("SELECT return_version FROM merchant_order WHERE order_no='old'").Scan(&version); err != nil || version != 0 {
		t.Fatal("old order acquired a return destination", version, err)
	}
	if err = m.Migrate(126); err == nil || !strings.Contains(err.Error(), "checkout_return_rollback_guard") {
		t.Fatal("rollback must preserve configured destinations", err)
	}
	if err = db.QueryRow("SELECT version FROM merchant_checkout_return WHERE merchant_id=1").Scan(&version); err != nil || version != 1 {
		t.Fatal("lost return version", version, err)
	}
}

func TestMerchantBalancePaymentMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "merchant_balance_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(68); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO merchant_user(email,password_hash) VALUES('upgrade@example.com','old')")
	mustExec(t, db, "INSERT INTO merchant_enterprise(main_account_id) VALUES(1)")
	mustExec(t, db, "INSERT INTO merchant_profile(enterprise_id,state,revision,details_json) VALUES(1,'active',1,'{}')")
	mustExec(t, db, `INSERT INTO merchant_order(merchant_id,order_no,merchant_name,title,amount_usd,valid_minutes,methods,share_token,pay_url,state,expires_at) VALUES(1,'old','Shop','Book',5,15,'balance','0123456789abcdef0123456789abcdef','https://example.test','open',TIMESTAMPADD(MINUTE,15,UTC_TIMESTAMP(3)))`)
	for _, v := range []uint{69, 68, 69} {
		if err = m.Migrate(v); err != nil {
			t.Fatal(err)
		}
	}
	_, _, full, err := testRun.NewDatabase(ctx, "merchant_payment_ddl")
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	loadMerchantDDL(t, full)
	for _, table := range []string{"merchant_balance_payment", "merchant_payable"} {
		var key, a, b string
		if err = db.QueryRow("SHOW CREATE TABLE "+table).Scan(&key, &a); err != nil {
			t.Fatal(err)
		}
		if err = full.QueryRow("SHOW CREATE TABLE "+table).Scan(&key, &b); err != nil || a != b {
			t.Fatal("schema mismatch", table, err)
		}
	}
	var state string
	if err = db.QueryRow("SELECT state FROM merchant_order WHERE order_no='old'").Scan(&state); err != nil || state != "open" {
		t.Fatal("original order", state, err)
	}
	mustExec(t, db, "INSERT INTO merchant_payable(merchant_id,balance_usd) VALUES(1,5)")
	if err = m.Migrate(68); err == nil {
		t.Fatal("rollback accepted financial history")
	}
	var balance string
	if err = db.QueryRow("SELECT balance_usd FROM merchant_payable WHERE merchant_id=1").Scan(&balance); err != nil || balance != "5.00" {
		t.Fatal("lost payable", balance, err)
	}
}

// An existing USDC quote can survive downgrade. A native merchant grant must
// remain recoverable even when the platform hasn't signed the transaction yet.
func TestMerchantBaseETHMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "merchant_eth_upgrade")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Migrate(71); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	insert := `INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at)
        VALUES(?,1,?,TIMESTAMPADD(SECOND,30,UTC_TIMESTAMP(3)))`
	mustExec(t, db, insert, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", `{"MerchantOrderIdx":"order","AssetID":"base-sepolia:usdc"}`)
	for _, version := range []uint{72, 71, 72} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, insert, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", `{"MerchantOrderIdx":"order","AssetID":"base-sepolia:eth"}`)
	if err = m.Migrate(71); err == nil || !strings.Contains(err.Error(), "merchant_eth_rollback_guard") {
		t.Fatal("native merchant grant must prevent downgrade", err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM deposit_quote_confirmation").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestMerchantBaseGasMigration(t *testing.T) {
	ctx := context.Background()
	name, dsn, db, err := testRun.NewDatabase(ctx, "base_gas_migration")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := migration.Open(dsn, name, "../../manifest/sql/diff/business", "business")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, version := range []uint{75, 74, 75} {
		if err = m.Migrate(version); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, db, "INSERT INTO user(id,nickname) VALUES(1,'payer')")
	mustExec(t, db, `INSERT INTO deposit_quote_confirmation(quote_idx,user_id,snapshot_json,quote_expires_at) VALUES(?,1,?,TIMESTAMPADD(SECOND,30,UTC_TIMESTAMP(3)))`, strings.Repeat("b", 32), `{"BasePaymentCapUSD":"0.00","BaseChangeCapUSD":"0.00"}`)
	if err = m.Migrate(74); err == nil || !strings.Contains(err.Error(), "base_grant_rollback_guard") {
		t.Fatal("lost zero-dollar authorization on downgrade", err)
	}
}
