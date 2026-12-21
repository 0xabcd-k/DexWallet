// Operate a reviewed Base Sepolia ETH or USDC merchant settlement. Never accepts a destination,
// principal, exchange rate or merchant fee authorization from the operator.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/ethereum/go-ethereum/crypto"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, sign, recover, check, assess, retry")
	idx := flag.String("settlement-idx", "", "reviewed Base settlement idx")
	hash := flag.String("hash", "", "current Base settlement transaction hash")
	keyFile := flag.String("sponsor-key-file", "", "dedicated Sepolia JSON hex key, for sign or retry only")
	limitText := flag.String("max-fee-wei", "", "operator fee ceiling for this transaction in wei")
	quote := flag.String("quote-idx", "", "accepted quote idx for signing")
	rpc := flag.String("rpc", "https://sepolia.base.org", "trusted Base Sepolia endpoint")
	var d bo.BaseSettlementDecision
	flag.StringVar(&d.Bearer, "responsibility", "", "merchant or platform for a finalized failure")
	flag.StringVar(&d.Operator, "operator", "", "reviewer of failure evidence")
	flag.StringVar(&d.Reason, "evidence", "", "evidence for the fee decision")
	flag.StringVar(&d.Next, "after-failure", "", "retry_ready to reserve or failed to release remaining funds")
	flag.Parse()
	signing := *action == "sign" || *action == "retry"
	limit, ok := new(big.Int).SetString(*limitText, 10)
	if *idx == "" || signing != (*keyFile != "") || signing && (!ok || limit.Sign() <= 0 || limit.BitLen() > 256 || *quote == "") || (*action == "sign" || *action == "inspect") != (*hash == "") {
		return errors.New("settlement idx required; only sign/retry take a key and require a quote idx and positive fee limit; all actions except inspect/sign require the current settlement hash")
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
	svc, err := bo.NewSepoliaBaseSettlements(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=123 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business migration 123 or later required")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 15 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: *rpc}}}, nil)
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
		var encoded string
		if json.Unmarshal(raw, &encoded) != nil {
			return errors.New("expected a dedicated JSON hex key")
		}
		key, e := crypto.HexToECDSA(strings.TrimPrefix(encoded, "0x"))
		if e != nil {
			return errors.New("invalid dedicated test key")
		}
		defer key.D.SetInt64(0)
		r, err = svc.Sign(ctx, chain, *idx, *quote, *hash, key, limit)
	case "assess":
		r, err = svc.Assess(ctx, *idx, *hash, d)
	case "check":
		r, err = svc.Advance(ctx, chain, *idx, *hash, true)
	case "recover":
		for {
			r, err = svc.Advance(ctx, chain, *idx, *hash, false)
			if err == nil && r.State != bo.SettlementPaying {
				break
			}
			if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(15 * time.Second):
			}
		}
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	fmt.Printf("settlement_idx=%s state=%s asset=%s recipient=%s net_wei=%s net_usdc_atoms=%d usd_per_usdc=%s first_receipt_fee_wei=%s amount_usd=%s usd_per_eth=%s hash=%s used_wei=%s fee_limit_wei=%s charged_usd=%s\n",
		*idx, r.State, r.AssetId, r.Recipient, r.NetWei, r.NetTokenAtoms, r.UsdPerToken, r.FirstReceiptFeeWei, r.AmountUsd.StringFixed(2), r.UsdPerEth, r.PayoutSignature, r.UsedFeeWei, r.FeeCapWei, r.ChargedUsd.StringFixed(2))
	if r.BasePayoutId.Valid {
		var fee, bearer, operator, reason, proof string
		if err = db.QueryRowContext(ctx, `SELECT COALESCE(CAST(actual_wei AS CHAR),'pending'),fee_bearer,operator_name,decision_reason,COALESCE(failure_json,'')
 FROM merchant_base_settlement_attempt WHERE payout_id=? AND settlement_id=?`, r.BasePayoutId.Int64, r.Id).Scan(&fee, &bearer, &operator, &reason, &proof); err != nil {
			return err
		}
		fmt.Printf("network_fee_wei=%s bearer=%s operator=%q reason=%q failure=%s\n", fee, bearer, operator, reason, proof)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
