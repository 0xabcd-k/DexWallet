// sol_deposit_devnet executes one accepted payment against a trusted Devnet RPC.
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

	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func run() error {
	idx := flag.String("quote", "", "single accepted Solana quote idx")
	merchant := flag.String("merchant-order", "", "settle only the specified Devnet merchant order")
	recipient := flag.String("recipient", "", "expected Devnet collection address")
	gross := flag.Int64("gross-lamports", 0, "exact gross transfer authorized for this order")
	usdc := flag.Uint64("usdc-atoms", 0, "exact gross Devnet USDC in millionths, mutually exclusive with gross-lamports")
	testUSDT := flag.Uint64("test-usdt-atoms", 0, "exact gross Devnet test USDT in millionths")
	mint := flag.String("test-usdt-mint", "", "expected Devnet test USDT mint for this order")
	funding := flag.Int64("max-funding-lamports", 0, "separate sponsor authorization for quoted SPL account funding")
	fee := flag.Int64("fee-lamports", 0, "authorized test sponsor fee, including on execution failure")
	keyFile := flag.String("sponsor-key-file", "", "dedicated Devnet sponsor CLI key file")
	rpc := flag.String("rpc", "https://api.devnet.solana.com", "trusted Devnet RPC")
	settleOnly := flag.Bool("settle-only", false, "credit a finalized local Solana deposit without a signer or RPC")
	resolveGas := flag.Bool("resolve-gas", false, "resolve only a finalized failure or an unsigned expiry on the original Devnet order")
	decision := flag.String("gas-decision", "", "ordinary_failure or platform_fault after checking cause")
	reason := flag.String("gas-reason", "", "evidence for the failure decision")
	original := flag.String("gas-signature", "", "exact finalized transaction ID under review")
	checkExpiry := flag.Bool("check-expiry", false, "recover one signed combined Solana merchant order from finalized history without signing or broadcasting")
	blockhashSlot := flag.Int64("blockhash-slot", 0, "verified original blockhash slot for a legacy combined order")
	flag.Parse()
	if (*checkExpiry && (*settleOnly || *resolveGas || *keyFile != "" || *merchant == "")) || (*blockhashSlot != 0 && !*checkExpiry) {
		return errors.New("expiry recovery requires a merchant order and a separate keyless invocation")
	}
	dsn, err := testenv.ValidateDSN(os.Getenv("DEXWALLET_MYSQL_DSN"), "deposit-credit")
	if err != nil {
		return err
	}
	dsn.ParseTime = true
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return err
	}
	defer db.Close()
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	var version int
	var dirty bool
	if err = db.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations_business").Scan(&version, &dirty); err != nil {
		return err
	}
	if dirty || version < 74 {
		return errors.New("clean business schema >=74 required")
	}
	conn := sqlx.NewSqlConnFromDB(db)
	runner, ledger := transaction.New(db), account.New(accounts.NewUserAccountModel(conn))
	if *resolveGas {
		if err := deposit.ResolveSolGas(ctx, runner, ledger, *idx, *original, *decision, *reason); err != nil {
			return err
		}
		var outcome, charged string
		if err := db.QueryRowContext(ctx, "SELECT failure_fee_outcome,COALESCE(CAST(failure_fee_charged_usd AS CHAR),'') FROM sol_deposit_order WHERE quote_idx=?", *idx).Scan(&outcome, &charged); err != nil {
			return err
		}
		fmt.Printf("quote=%s fee_outcome=%q charged_usd=%q\n", *idx, outcome, charged)
		return nil
	}
	if *decision != "" || *reason != "" || *original != "" {
		return errors.New("fee decision requires -resolve-gas")
	}
	credit := func(ctx context.Context) error {
		if *merchant != "" {
			return deposit.SettleMerchantSol(ctx, runner, ledger, *idx, *merchant)
		}
		row, err := deposit.CreditSol(ctx, runner, ledger, *idx, func(id int64) (string, error) {
			codec, err := idcodec.New(os.Getenv("DEXWALLET_ID_SECRET"), idcodec.User)
			if err != nil {
				return "", fmt.Errorf("beneficiary credit requires DEXWALLET_ID_SECRET: %w", err)
			}
			return codec.Encode(id)
		})
		if err != nil {
			return err
		}
		fmt.Printf("order=%s credited_usd=%s credited_at=%s\n", row.OrderIdx, row.CreditedUsd.Decimal.StringFixed(2), row.CreditedAt.Time.UTC().Format(time.RFC3339Nano))
		return nil
	}
	if *settleOnly {
		return credit(ctx)
	}
	cfg := chainassets.Config{Timeout: 10 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: *rpc}}}
	assets, err := chainassets.New(cfg, nil)
	if err != nil {
		return err
	}
	defer assets.Close()
	recoverExpiry := func() error {
		ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
		defer cancel()
		if version < 87 {
			return errors.New("clean business schema >=87 required for combined Solana expiry recovery")
		}
		for {
			row, err := deposit.CheckCombinedSolExpiry(ctx, conn, runner, assets, *idx, *merchant, *blockhashSlot)
			if err != nil {
				return err
			}
			switch row.ExecutionState {
			case deposit.SolExpiredUnpaid, deposit.SolFailed, deposit.SolFinalized:
				if err = credit(ctx); err != nil {
					return err
				}
				fmt.Printf("quote=%s state=%s tx=%s settled=true\n", *idx, row.ExecutionState, row.TxSignature.String)
				return nil
			}
		}
	}
	if *checkExpiry {
		return recoverExpiry()
	}
	terms := chainassets.SolDepositTerms{MerchantOrderIdx: *merchant, Recipient: *recipient, GrossLamports: *gross, FeeLamports: *fee, MaxFundingLamports: *funding}
	if *usdc > 0 {
		terms.TokenAssetID, terms.TokenAtoms = chainassets.SolanaDevnetUSDC, *usdc
	}
	if *testUSDT > 0 || *mint != "" {
		if *usdc != 0 || *testUSDT == 0 || *mint == "" {
			return errors.New("test USDT requires its mint, quantity and a single transfer asset")
		}
		terms.TokenAssetID, terms.TokenAtoms = chainassets.SolanaDevnetTestUSDTPrefix+*mint, *testUSDT
	}
	if !terms.Valid() {
		return errors.New("invalid Devnet asset, gross or sponsor budget")
	}
	raw, err := os.ReadFile(*keyFile)
	if err != nil {
		return err
	}
	defer clear(raw)
	var key ed25519.PrivateKey
	if json.Unmarshal(raw, &key) != nil {
		return errors.New("invalid Devnet CLI key file")
	}
	defer clear(key)
	work, err := deposit.NewSolExecution(conn, assets, *idx, terms, key)
	if err != nil {
		return err
	}
	for {
		row, err := work.Step(ctx)
		if row != nil {
			fmt.Printf("order=%s state=%s tx=%s fee_lamports=%d funding_lamports=%d slot=%d\n", row.OrderIdx, row.ExecutionState, row.TxSignature.String, row.ActualLamportsFee, row.ActualFundingLamports, row.FinalizedSlot)
		}
		if err != nil {
			// An RPC failure after signing is ambiguous. Keep observing the original
			// ID on this run, and across invocations if the deadline is reached.
			if row == nil || (row.ExecutionState != deposit.SolSigned && row.ExecutionState != deposit.SolSubmitted) {
				return err
			}
			fmt.Fprintln(os.Stderr, err)
		}
		switch row.ExecutionState {
		case deposit.SolExpiredUnpaid, deposit.SolFinalized:
			return credit(ctx)
		case deposit.SolFailed, deposit.SolReview:
			if *merchant != "" && (row.ExecutionState == deposit.SolFailed || !row.TxSignature.Valid) {
				return credit(ctx)
			}
			if row.ExecutionState == deposit.SolFailed || !row.TxSignature.Valid {
				if err := deposit.ResolveSolGas(ctx, runner, ledger, *idx, "", "", ""); err != nil {
					return err
				}
			}
			if *merchant != "" && row.TxSignature.Valid && version >= 87 {
				var combined bool
				if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM merchant_combined_sol_quote WHERE quote_idx=? AND state='accepted')", *idx).Scan(&combined); err != nil {
					return err
				}
				if combined {
					return recoverExpiry()
				}
			}
			return fmt.Errorf("order requires inspection: %s", row.ExecutionState)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
