// Operate a reviewed Devnet SOL, USDC or project test USDT merchant settlement. Never accepts a destination,
// principal, exchange rate or merchant fee authorization from the operator.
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
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, sign, recover, check, assess, retry")
	idx := flag.String("settlement-idx", "", "reviewed Solana settlement idx")
	signature := flag.String("signature", "", "current outgoing settlement signature")
	keyFile := flag.String("sponsor-key-file", "", "dedicated Devnet CLI key, for sign or retry only")
	limit := flag.Int64("max-fee-lamports", 0, "operator fee ceiling for this signature")
	funding := flag.Int64("max-funding-lamports", 0, "operator ceiling for token ATA creation, separate from Gas")
	mint := flag.String("test-usdt-mint", "", "expected project mint for test USDT sign or retry")
	quote := flag.String("quote-idx", "", "accepted quote idx for signing")
	rpc := flag.String("rpc", "https://api.devnet.solana.com", "trusted Devnet endpoint")
	var d bo.SolSettlementDecision
	flag.StringVar(&d.Bearer, "responsibility", "", "merchant or platform for a finalized failure")
	flag.StringVar(&d.Operator, "operator", "", "reviewer of failure evidence")
	flag.StringVar(&d.Reason, "evidence", "", "evidence for the fee decision")
	flag.StringVar(&d.Next, "after-failure", "", "retry_ready to reserve or failed to release remaining funds")
	flag.Parse()
	signing := *action == "sign" || *action == "retry"
	if *idx == "" || signing != (*keyFile != "") || signing && (*limit <= 0 || *quote == "") || (*action == "sign" || *action == "inspect") != (*signature == "") {
		return errors.New("settlement idx required; only sign/retry take a key and require a quote idx and positive fee limit; all actions except inspect/sign require the current settlement signature")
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
	svc, err := bo.NewDevnetSolSettlements(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=122 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business migration 122 or later required")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 15 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, URL: *rpc, TestUSDTContract: *mint}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	r, err := svc.Find(ctx, *idx)
	if err != nil {
		return err
	}
	switch *action {
	case "inspect":
	case "sign", "retry":
		raw, e := os.ReadFile(*keyFile)
		if e != nil {
			return e
		}
		defer clear(raw)
		var key ed25519.PrivateKey
		if json.Unmarshal(raw, &key) != nil {
			return errors.New("invalid dedicated Devnet sponsor file")
		}
		defer clear(key)
		r, err = svc.SignWithFundingLimit(ctx, chain, *idx, *quote, *signature, key, *limit, *funding)
	case "assess":
		r, err = svc.Assess(ctx, *idx, *signature, d)
	case "check":
		r, err = svc.Advance(ctx, chain, *idx, *signature, true)
	case "recover":
		for {
			r, err = svc.Advance(ctx, chain, *idx, *signature, false)
			if err == nil && r.State != bo.SettlementPaying {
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
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	fmt.Printf("settlement_idx=%s state=%s recipient=%s net_lamports=%d amount_usd=%s usd_per_sol=%s signature=%s used_lamports=%d fee_limit_lamports=%d charged_usd=%s\n",
		*idx, r.State, r.Recipient, r.NetLamports, r.AmountUsd.StringFixed(2), r.UsdPerSol, r.PayoutSignature, r.UsedFeeLamports, r.FeeCapLamports, r.ChargedUsd.StringFixed(2))
	if r.NetTokenAtoms > 0 {
		fmt.Printf("asset=%s net_token_atoms=%d usd_per_token=%s funding_limit_lamports=%d funded_lamports=%d\n", r.AssetId, r.NetTokenAtoms, r.UsdPerToken, r.FundingCapLamports, r.FundedLamports)
	}
	if r.PayoutId.Valid {
		var outcome, decision, operator, reason, proof, scan string
		var fee int64
		if err = db.QueryRowContext(ctx, `SELECT outcome,network_fee,fee_bearer,operator_name,decision_reason,COALESCE(failure_json,''),COALESCE(scan_json,'')
 FROM merchant_sol_settlement_attempt WHERE payout_id=?`, r.PayoutId.Int64).Scan(&outcome, &fee, &decision, &operator, &reason, &proof, &scan); err != nil {
			return err
		}
		fmt.Printf("outcome=%s network_fee_lamports=%d bearer=%s operator=%q reason=%q failure=%s scan=%s\n", outcome, fee, decision, operator, reason, proof, scan)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
