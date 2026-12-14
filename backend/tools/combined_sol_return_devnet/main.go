// Inspect and resolve an independently verified late Devnet SOL or SPL token receipt.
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
	mode := flag.String("action", "inspect", "inspect, review, sign, recover, check, assess or retry")
	sig := flag.String("signature", "", "independent incoming Devnet transaction")
	outgoing := flag.String("return-signature", "", "original outgoing signature for check or retry")
	slot := flag.Int64("blockhash-slot", 0, "original Devnet blockhash slot for a legacy refund")
	ix := flag.Int("instruction", 0, "incoming transfer instruction index")
	fault := flag.String("responsibility", "", "platform or payer responsibility; none for proven nonexecution")
	operator := flag.String("operator", "", "reviewer")
	reason := flag.String("evidence", "", "evidence supporting the responsibility decision")
	keyfile := flag.String("sponsor-key-file", "", "dedicated Devnet sponsor CLI key file, sign only")
	funding := flag.Int64("max-funding-lamports", 0, "separate ATA funding limit for an SPL token return")
	fee := flag.Int64("max-fee-lamports", 0, "operator ceiling for this single return")
	mint := flag.String("test-usdt-mint", "", "Devnet project mint for a test USDT return")
	rpc := flag.String("rpc", "https://api.devnet.solana.com", "trusted Devnet RPC")
	flag.Parse()
	if *sig == "" || *ix < 0 || (*mode != "sign" && *mode != "retry" && *keyfile != "") {
		return errors.New("incoming transaction and instruction required; only sign and retry accept a key")
	}
	if (*mode == "check" || *mode == "assess" || *mode == "retry") && *outgoing == "" {
		return errors.New("original outgoing -return-signature required")
	}
	if *slot < 0 || (*slot != 0 && *mode != "check") {
		return errors.New("-blockhash-slot is only valid for archive checking")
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
	if err = db.QueryRowContext(ctx, "SELECT version>=91 AND dirty=0 FROM schema_migrations_business").Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errors.New("clean business schema >=91 required")
	}
	conn := sqlx.NewSqlConnFromDB(db)
	service := solreturn.New(conn, transaction.New(db), account.New(am.NewUserAccountModel(conn)))
	k := solreturn.Key{Signature: *sig, Instruction: *ix}
	var row solreturn.Case
	var attempt solreturn.Attempt
	switch *mode {
	case "inspect":
		if *outgoing != "" {
			row, attempt, err = service.Attempt(ctx, k, *outgoing)
		} else {
			row, err = service.Find(ctx, k)
		}
	case "assess":
		row, attempt, err = service.Assess(ctx, k, *outgoing, solreturn.RetryDecision{Bearer: *fault, Operator: *operator, Reason: *reason})
	case "review":
		row, err = service.Review(ctx, k, *fault, *operator, *reason)
	case "sign", "recover", "check", "retry":
		chain, e := chainassets.New(chainassets.Config{Timeout: 15 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: *rpc, TestUSDTContract: *mint}}}, nil)
		if e != nil {
			return e
		}
		defer chain.Close()
		if *mode == "sign" || *mode == "retry" {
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
			if *mode == "retry" {
				row, err = service.Retry(ctx, chain, k, *outgoing, solreturn.RetryDecision{Bearer: *fault, Operator: *operator, Reason: *reason}, key, solreturn.Limits{Fee: *fee, Funding: *funding})
			} else {
				row, err = service.Sign(ctx, chain, k, key, solreturn.Limits{Fee: *fee, Funding: *funding})
			}
		} else if *mode == "check" {
			row, attempt, err = service.Check(ctx, chain, k, *outgoing, *slot)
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
	if attempt.PayoutId != 0 {
		fmt.Printf("checked_signature=%s outcome=%s spent_lamports=%d bearer=%s reviewer=%q reason=%q blockhash_slot=%d scan=%s replacement_id=%d\n", *outgoing, attempt.Outcome, attempt.NetworkFee, attempt.FeeBearer, attempt.OperatorName, attempt.DecisionReason, attempt.BlockhashSlot, attempt.ScanJson.String, attempt.ReplacementId.Int64)
	}
	fmt.Printf("incoming=%s instruction=%d asset=%s amount_atoms=%s source=%s eligibility=%s responsibility=%s operator=%q evidence=%q fee_consent=%t fee_rule=%s assessed_lamports=%d payout=%s recovery=%s returned=%t charged_usd=%s funding_cap_lamports=%d funded_lamports=%d charged_funding_usd=%s\n", row.Signature, row.Instruction, row.AssetID, row.Atoms, row.Source, row.Eligibility, row.Responsibility, row.ReviewedBy, row.ReviewReason, row.AuthorizedAt.Valid, row.FeeRule, row.PriorPayerFee, row.PayoutSignature.String, row.PayoutRecovery.String, row.ReturnedAt.Valid, row.ChargedUsd.Decimal.StringFixed(2), row.FundingCapLamports, row.Funded.Int64, row.ChargedFundingUsd.StringFixed(2))
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
