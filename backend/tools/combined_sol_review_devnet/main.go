// Inspect and assign overdue combined SOL signature checks in an isolated Devnet database.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func run() error {
	action := flag.String("action", "list", "list, assign or history")
	kind := flag.String("kind", "", "payment or refund")
	id := flag.Int64("source-id", 0, "source id from the queue")
	sig := flag.String("signature", "", "original outgoing or payment signature from the queue")
	version := flag.Int64("revision", -1, "current revision from the queue; zero when unassigned")
	operator := flag.String("operator", "", "operator recording this handoff")
	owner := flag.String("owner", "", "responsible reviewer; optional list filter")
	missing := flag.String("missing", "", "chain evidence still required")
	next := flag.String("next", "", "next check time with timezone (RFC3339)")
	due := flag.Bool("due", true, "only show checks due now")
	limit := flag.Int("limit", 50, "page size, 1..200")
	offset := flag.Int("offset", 0, "number of queue entries to skip")
	flag.Parse()
	if *action != "list" && *kind != paymentreview.Payment && *kind != paymentreview.Refund {
		return errors.New("this Devnet tool only supports payment and refund")
	}
	cfg, err := testenv.ValidateDSN(os.Getenv("DEXWALLET_MYSQL_DSN"), "deposit-credit")
	if err != nil {
		return err
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=90 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=90 required")
	}
	// Pure SOL payments share the signature table but use the audited admin
	// endpoint. Keep this local tool scoped to combined quotes.
	if *action != "list" && *kind == paymentreview.Payment {
		var combined bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sol_deposit_order d
			JOIN merchant_combined_sol_quote q ON q.quote_idx=d.quote_idx WHERE d.id=?)`, *id).Scan(&combined)
		if err != nil {
			return err
		}
		if !combined {
			return paymentreview.ErrInactive
		}
	}
	service := paymentreview.New(sqlx.NewSqlConnFromDB(db), transaction.New(db))
	key := paymentreview.Key{Kind: *kind, SourceID: *id, Signature: *sig}
	out := json.NewEncoder(os.Stdout)
	switch *action {
	case "list":
		rows, err := service.List(ctx, paymentreview.Filter{Owner: *owner, DueOnly: *due, Limit: *limit, Offset: *offset})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err = out.Encode(row); err != nil {
				return err
			}
		}
	case "assign":
		at, err := time.Parse(time.RFC3339Nano, *next)
		if err != nil {
			return fmt.Errorf("next check: %w", err)
		}
		return service.Assign(ctx, key, *version, paymentreview.Assignment{Operator: *operator, Owner: *owner, MissingEvidence: *missing, NextCheck: at})
	case "history":
		rows, err := service.History(ctx, key)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err = out.Encode(row); err != nil {
				return err
			}
		}
	default:
		return errors.New("unknown action")
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
