// ton_deposit_testnet executes or recovers an already authorized test deposit by quote ID.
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
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	accounts "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type operator struct {
	*chainassets.Service
	route chainassets.TONDepositFeeConfig
}

func (n operator) CheckTONDeposit(ctx context.Context, q chainassets.DepositPreview, u, p []byte) error {
	return n.RecheckTONRelay(ctx, q, u, p, n.route)
}

func run() error {
	payer := flag.String("payer", "", "expected source W5 address (raw)")
	platform := flag.String("platform", "", "expected platform W5 address (raw), required to broadcast")
	emulator := flag.String("tonapi", "https://testnet.tonapi.io", "TonAPI testnet for pre-broadcast emulation with placeholder signatures")
	keyFile := flag.String("platform-phrase-file", "", "dedicated test W5 mnemonic file (first signature only)")
	gross := flag.Int64("max-gross-nano", 0, "maximum user transfer in nanoTON")
	jetton := flag.Int64("max-jetton-atoms", 0, "maximum test USDT in six-decimal units (Jetton orders only)")
	fee := flag.Int64("max-fee-nano", 0, "maximum authorized network fee in nanoTON")
	change := flag.Bool("merchant-change", false, "execute or recover the original merchant return; bound TON with max-gross-nano or USDT with max-jetton-atoms")
	audit := flag.Bool("audit-authorization", false, "audit payer authorization, W5 relay funding and final principal receipt (read-only)")
	idx := flag.String("quote", "", "original TON Testnet deposit quote ID")
	rpc := flag.String("rpc", "https://testnet.toncenter.com", "trusted TON Center testnet")
	decision := flag.String("fee-decision", "", "ordinary_failure or platform_fault after finalized non-delivery")
	dispatch := flag.String("dispatch", "", "original dispatch body hash for the fee decision")
	reason := flag.String("reason", "", "evidence for the fee decision")
	reserve := flag.Int64("max-reserve-nano", 0, "maximum test USDT wallet funding within max-fee-nano for an independent refund")
	refundHash := flag.String("independent-receipt", "", "review a separate TON recipient transaction after a terminated combined checkout")
	liability := flag.String("responsibility", "", "payer or platform for the independent return")
	reviewer := flag.String("reviewer", "", "operator recording the responsibility decision")
	until := flag.Int64("approve-until", 0, "independent refund fee approval deadline, Unix seconds")
	flag.Parse()
	review := *refundHash != ""
	if review && (*change || *audit || *keyFile != "" || *dispatch != "" || *decision != "") || !review && (*liability != "" || *reviewer != "" || *until != 0 || *reserve != 0) {
		return errors.New("independent receipt review must run separately without a signing key")
	}
	if *change && *audit {
		return errors.New("use one TON operation at a time")
	}
	if !review && (*decision != "" || *dispatch != "" || *reason != "") && (*audit || *decision == "" || *dispatch == "" || *reason == "" || *keyFile != "") {
		return errors.New("fee review requires a separate decision, dispatch and reason")
	}
	if len(*idx) != 32 {
		return errors.New("original quote ID required")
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	var v int
	if err = db.QueryRowContext(ctx, "SELECT version FROM schema_migrations_business WHERE dirty=0").Scan(&v); err != nil {
		return err
	}
	if *change && v < 83 {
		return errors.New("TON merchant change requires business 83")
	}
	if !*change && !*audit && v < 84 {
		return errors.New("TON main payment execution requires clean business schema >=84")
	}
	if v < 78 {
		return errors.New("TON deposits require clean business schema >=78")
	}
	node, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: chainassets.TONDepositTestMaster, URL: *rpc}}}, nil)
	if err != nil {
		return err
	}
	defer node.Close()
	if *audit {
		var snapshot, signature, orderSig, authHash string
		err := db.QueryRowContext(ctx, `SELECT c.snapshot_json, o.user_signature, o.order_signature, o.auth_hash
			FROM deposit_quote_confirmation c JOIN ton_deposit_order o ON o.quote_idx=c.quote_idx WHERE c.quote_idx=?`, *idx).Scan(&snapshot, &signature, &orderSig, &authHash)
		if err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err = json.Unmarshal([]byte(snapshot), &q); err != nil {
			return err
		}
		if q.QuoteIdx != *idx {
			return errors.New("snapshot differs from requested quote")
		}
		result, err := chainreceipt.AuditTONDeposit(ctx, node, q, signature, orderSig)
		if err != nil {
			return err
		}
		if result.AuthHash != authHash {
			return errors.New("signed authorization differs from stored hash")
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	conn := sqlx.NewSqlConnFromDB(db)
	if review {
		if *jetton > 0 && v < 97 {
			return errors.New("independent USDT refunds require business 97")
		}
		if v < 96 {
			return errors.New("TON independent returns require business 96")
		}
		ref, err := chainreceipt.NewTON(conn, transaction.New(db), node).ReviewCombinedReturn(ctx, chainreceipt.TONReturnReview{
			QuoteIdx: *idx, Hash: *refundHash, Responsibility: *liability, Reviewer: *reviewer, Reason: *reason, AmountNano: *gross, JettonAtoms: *jetton, ReserveCapNano: *reserve, FeeCapNano: *fee, ApproveUntil: *until,
		})
		if err != nil {
			return err
		}
		fmt.Printf("independent TON refund quote %s\n", ref)
		return nil
	}
	var key ed25519.PrivateKey
	if *keyFile != "" {
		raw, e := os.ReadFile(*keyFile)
		if e != nil {
			return e
		}
		defer clear(raw)
		key, e = wallet.SeedToPrivateKey(strings.Fields(string(raw)), "", false)
		if e != nil {
			return e
		}
		defer clear(key)
	}
	b := deposit.TonBudget{Sender: *payer, Recipient: *platform, MaxGrossNano: *gross, MaxJettonAtoms: *jetton, MaxFeeNano: *fee}
	exec := deposit.NewTonExecution(conn, transaction.New(db), account.New(accounts.NewUserAccountModel(conn)), operator{node, chainassets.TONDepositFeeConfig{PlatformWallet: *platform, TonAPIURL: *emulator}})
	if *change && *decision != "" {
		return exec.ResolveMerchantReturnGas(ctx, *idx, *dispatch, *decision, *reason)
	}
	if *change {
		for ctx.Err() == nil {
			c, e := exec.StepMerchantReturn(ctx, node, *idx, chainassets.TONDepositFeeConfig{PlatformWallet: *platform, TonAPIURL: *emulator}, b, key)
			if c != nil {
				fmt.Printf("quote=%s dispatch=%s receive=%s failure_state=%s used_failure_nano=%d\n", c.QuoteIdx, c.BodyHash, c.ReceiveHash.String, c.FailureState, c.UsedFailureNano)
			}
			if e != nil {
				return e
			}
			if c == nil {
				fmt.Println("No change due")
				return nil
			}
			if c.ChargedUsd.Valid && !c.ReceiveHash.Valid {
				return errors.New("change fee budget exhausted; full return is still due")
			}
			if c.ReceiveHash.Valid {
				if c.SentJettonAtoms.Valid {
					fmt.Printf("returned_usdt_atoms=%d network_nano=%d funding_nano=%d charged_usd=%s\n", c.SentJettonAtoms.Int64, c.FeeNano.Int64, c.FundingNano.Int64, c.ChargedUsd.Decimal.StringFixed(2))
				}
				return nil
			}
			time.Sleep(3 * time.Second)
		}
		return ctx.Err()
	}
	if *decision != "" {
		return exec.ResolveDepositGas(ctx, *idx, *dispatch, *decision, *reason)
	}
	for {
		o, err := exec.Step(ctx, *idx, b, key)
		if o != nil {
			fmt.Printf("order=%s state=%s dispatch=%s receive=%s", o.QuoteIdx, o.State, o.DispatchHash.String, o.ReceiveHash.String)
			if o.ActualFeeNano.Valid {
				fmt.Printf(" fee_nano=%d", o.ActualFeeNano.Int64)
			}
			if o.ExecutionFailed != 0 && o.ActualFeeNano.Valid && !o.ReceiveHash.Valid {
				fmt.Printf(" dispatch_not_sent=true platform_storage_nano=%d", o.PlatformStorageNano.Int64)
				if o.FailurePlatformShortfall.Valid {
					fmt.Printf(" platform_shortfall=%t", o.FailurePlatformShortfall.Int64 != 0)
				}
			}
			if o.FailureFeeCapUsd.Valid {
				fmt.Printf(" failure_cap_usd=%s outcome=%s", o.FailureFeeCapUsd.Decimal.StringFixed(2), o.FailureFeeOutcome)
				if o.FailureFeeChargedUsd.Valid {
					fmt.Printf(" charged_usd=%s", o.FailureFeeChargedUsd.Decimal.StringFixed(2))
				}
			}
			if o.CreditedUsd.Valid {
				fmt.Printf(" credited_usd=%s", o.CreditedUsd.Decimal.StringFixed(2))
			}
			fmt.Println()
		}
		if err != nil {
			return err
		}
		if o.State == deposit.TonFailed && o.FailureFeeOutcome == "" {
			return errors.New("finalized non-delivery: use -dispatch, -fee-decision and -reason to settle the reserved fee")
		}
		if o.State == deposit.TonCredited || o.State == deposit.TonFailed {
			return nil
		}
		waitingForExpiryProof := o.FailureFeeCapUsd.Valid && o.ExecutionFailed == 1 && o.FailureFeeOutcome == "" && !o.ReceiveHash.Valid
		if o.State == deposit.TonReview && !waitingForExpiryProof {
			return errors.New("TON deposit requires review")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
