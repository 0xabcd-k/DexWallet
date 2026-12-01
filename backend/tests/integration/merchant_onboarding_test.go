//go:build integration

package integration

import (
	"context"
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
