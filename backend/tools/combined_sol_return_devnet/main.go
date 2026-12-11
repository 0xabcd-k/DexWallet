// Inspect and resolve an independently verified late Devnet SOL receipt.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func run() error {
	mode := flag.String("action", "inspect", "inspect, review, sign or recover")
	sig := flag.String("signature", "", "independent incoming Devnet transaction")
	ix := flag.Int("instruction", 0, "incoming transfer instruction index")
	fault := flag.String("responsibility", "", "verified platform or payer responsibility")
	operator := flag.String("operator", "", "reviewer")
	reason := flag.String("evidence", "", "evidence supporting the responsibility decision")
	keyfile := flag.String("sponsor-key-file", "", "dedicated Devnet sponsor CLI key file, sign only")
	fee := flag.Int64("max-fee-lamports", 0, "operator ceiling for this single return")
	rpc := flag.String("rpc", "https://api.devnet.solana.com", "trusted Devnet RPC")
	flag.Parse()
	if *sig == "" || *ix < 0 || (*mode != "sign" && *keyfile != "") {
		return errors.New("incoming transaction and instruction required; only signing accepts a key")
	}
	cfg, err := testenv.ValidateDSN(os.Getenv("DEXWALLET_MYSQL_DSN"), "deposit-credit")
	if err != nil {
		return err
	}
	cfg.ParseTime = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, end := context.WithTimeout(ctx, 3*time.Minute)
	defer end()
	var ok bool
	if err = db.QueryRowContext(ctx, "SELECT version>=88 AND dirty=0 FROM schema_migrations_business").Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("clean business schema >=88 required")
	}
	conn := sqlx.NewSqlConnFromDB(db)
	service := solreturn.New(conn, transaction.New(db), account.New(am.NewUserAccountModel(conn)))
	k := solreturn.Key{Signature: *sig, Instruction: *ix}
	var row solreturn.Case
	switch *mode {
	case "inspect":
		row, err = service.Find(ctx, k)
	case "review":
		row, err = service.Review(ctx, k, *fault, *operator, *reason)
	case "sign", "recover":
		chain, e := chainassets.New(chainassets.Config{Timeout: 15 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: *rpc}}}, nil)
		if e != nil {
			return e
		}
		defer chain.Close()
		if *mode == "sign" {
			raw, e := os.ReadFile(*keyfile)
			if e != nil {
				return e
			}
			defer clear(raw)
			var key ed25519.PrivateKey
			if e = json.Unmarshal(raw, &key); e != nil {
				return errors.New("invalid dedicated Devnet key file")
			}
			defer clear(key)
			row, err = service.Sign(ctx, chain, k, key, *fee)
		} else {
			for {
				row, err = service.Step(ctx, chain, k)
				if row.ReturnedAt.Valid && err == nil {
					break
				}
				if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
					return err
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(2 * time.Second):
				}
			}
		}
	default:
		return errors.New("unknown return action")
	}
	if err != nil {
		return err
	}
	fmt.Printf("incoming=%s instruction=%d amount_lamports=%s source=%s eligibility=%s responsibility=%s operator=%q evidence=%q fee_consent=%t payout=%s recovery=%s returned=%t charged_usd=%s\n", row.Signature, row.Instruction, row.Atoms, row.Source, row.Eligibility, row.Responsibility, row.ReviewedBy, row.ReviewReason, row.AuthorizedAt.Valid, row.PayoutSignature.String, row.PayoutRecovery.String, row.ReturnedAt.Valid, row.ChargedUsd.Decimal.StringFixed(2))
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
