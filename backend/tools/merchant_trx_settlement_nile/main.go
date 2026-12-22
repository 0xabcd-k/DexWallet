// Operate a reviewed TRON Nile TRX or project test USDT merchant settlement. Never accepts a destination,
// principal, exchange rate or merchant fee authorization from the operator.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	idx := flag.String("settlement-idx", "", "reviewed Nile settlement idx")
	hash := flag.String("hash", "", "current Nile settlement transaction hash")
	keyFile := flag.String("sponsor-key-file", "", "dedicated Nile JSON hex key, for sign or retry only")
	limit := flag.Int64("max-fee-sun", 0, "operator fee ceiling for this transaction in sun")
	quote := flag.String("quote-idx", "", "accepted quote idx for signing")
	rpc := flag.String("rpc", "https://nile.trongrid.io", "trusted TRON Nile endpoint")
	var d bo.NileSettlementDecision
	flag.StringVar(&d.Bearer, "responsibility", "", "merchant or platform for a finalized failure")
	flag.StringVar(&d.Operator, "operator", "", "reviewer of failure evidence")
	flag.StringVar(&d.Reason, "evidence", "", "evidence for the fee decision")
	flag.StringVar(&d.Next, "after-failure", "", "retry_ready to reserve or failed to release remaining funds")
	flag.Parse()
	signing := *action == "sign" || *action == "retry"

	if *idx == "" || signing != (*keyFile != "") || signing && (*limit <= 0 || *quote == "") || (*action == "sign" || *action == "inspect") != (*hash == "") {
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
	svc, err := bo.NewNileSettlements(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=124 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business migration 124 or later required")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TRONNile, URL: *rpc, TestUSDTContract: chainassets.NileDepositUSDTContract}}}, nil)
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
		r, err = svc.Sign(ctx, chain, *idx, *quote, *hash, key, *limit)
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
			case <-time.After(5 * time.Second):
			}
		}
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	fmt.Printf("settlement_idx=%s state=%s asset=%s recipient=%s net_sun=%d amount_usd=%s usd_per_trx=%s tx_id=%s estimated_fee_sun=%d first_receipt_fee_sun=%d used_sun=%d fee_limit_sun=%d charged_usd=%s\n",
		*idx, r.State, r.AssetId, r.Recipient, r.NetSun, r.AmountUsd.StringFixed(2), r.UsdPerTrx, r.PayoutSignature, r.EstimatedFeeSun, r.FirstReceiptFeeSun, r.UsedFeeSun, r.FeeCapSun, r.ChargedUsd.StringFixed(2))
	if r.AssetId == chainassets.NileWithdrawalUSDT {
		fmt.Printf("net_token_atoms=%d usd_per_token=%s energy_limit_sun=%d estimated_energy_sun=%d estimated_bandwidth_sun=%d\n", r.NetTokenAtoms, r.UsdPerToken, r.EnergyLimitSun, r.EstimatedEnergySun, r.EstimatedFeeSun-r.EstimatedEnergySun)
	}
	if r.TronPayoutId.Valid {
		var fee, bearer, operator, reason, proof string
		if err = db.QueryRowContext(ctx, `SELECT COALESCE(CAST(actual_sun AS CHAR),'pending'),fee_bearer,operator_name,decision_reason,COALESCE(failure_json,'')
 FROM merchant_nile_settlement_attempt WHERE payout_id=? AND settlement_id=?`, r.TronPayoutId.Int64, r.Id).Scan(&fee, &bearer, &operator, &reason, &proof); err != nil {
			return err
		}
		fmt.Printf("network_fee_sun=%s bearer=%s operator=%q reason=%q failure=%s\n", fee, bearer, operator, reason, proof)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
