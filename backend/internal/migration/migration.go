// Package migration is tooling-only; applications do not run migrations on startup.
package migration

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/beta"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	driver "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	mysql "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

// Open requires agreement between the explicit target and the secret DSN.
// The caller must close the returned migrator, which owns the SQL connection.
func Open(dsn, database, directory, source string) (*migrate.Migrate, error) {
	if source != "examples" && source != "business" {
		return nil, errors.New("unknown migration source")
	}
	if dsn == "" || database == "" || directory == "" {
		return nil, errors.New("DSN, explicit database and migration directory are required")
	}
	cfg, err := testenv.ValidateDSN(dsn, "migration")
	if err != nil {
		return nil, err
	}
	if cfg.DBName != database {
		return nil, errors.New("DSN database does not match explicit target")
	}
	return open(cfg, directory, source)
}

// OpenBeta accepts no arbitrary target or migration path. The local test
// guard above remains independent of this one-shot Compose job.
func OpenBeta(password string) (*migrate.Migrate, error) {
	if password == "" {
		return nil, errors.New("missing beta migration password")
	}
	cfg := driver.NewConfig()
	cfg.User, cfg.Passwd = beta.MigrationUser, password
	cfg.Net, cfg.Addr, cfg.DBName = "tcp", beta.MySQLAddress, beta.Database
	return open(cfg, "manifest/sql/diff/business", "business")
}

func open(cfg *driver.Config, directory, source string) (*migrate.Migrate, error) {
	database := cfg.DBName
	cfg.MultiStatements = true
	cfg.Timeout = 10 * time.Second
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	table := "schema_migrations"
	if source == "business" {
		table = "schema_migrations_business"
	}
	databaseDriver, err := mysql.WithInstance(db, &mysql.Config{DatabaseName: database, MigrationsTable: table})
	if err != nil {
		db.Close()
		return nil, err
	}
	abs, err := filepath.Abs(directory)
	if err != nil {
		databaseDriver.Close()
		return nil, err
	}
	sourceURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
	m, err := migrate.NewWithDatabaseInstance(sourceURL, database, databaseDriver)
	if err != nil {
		databaseDriver.Close()
		return nil, err
	}
	return m, nil
}
