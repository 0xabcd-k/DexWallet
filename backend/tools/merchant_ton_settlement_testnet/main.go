// Operate a reviewed TON Testnet merchant settlement. Never accepts a destination,
// principal, exchange rate or merchant fee authorization from the operator.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, sign, recover, check, assess, retry")
	idx := flag.String("settlement-idx", "", "reviewed TON settlement idx")
	hash := flag.String("hash", "", "current TON settlement signed body hash")
	keyFile := flag.String("sponsor-key-file", "", "dedicated TON testnet hex seed, for sign or retry only")
	limit := flag.Int64("max-fee-nano", 0, "operator fee ceiling for this transaction in nanoton")
	quote := flag.String("quote-idx", "", "accepted quote idx for signing")
	rpc := flag.String("rpc", "https://testnet.toncenter.com", "trusted TON Testnet endpoint")
	var d bo.TONSettlementDecision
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
	svc, err := bo.NewTONSettlements(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=126 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business migration 126 or later required")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: *rpc, TestUSDTContract: chainassets.TONDepositTestMaster, APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, nil)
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
		key, e := withdrawalprobe.ReadTONTestKey(*keyFile)
		if e != nil {
			return e
		}
		defer clear(key)
		r, err = svc.Sign(ctx, chain, *idx, *quote, *hash, key, *limit, "https://testnet.tonapi.io")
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
	fmt.Printf("settlement_idx=%s state=%s recipient=%s sent_nano=%d estimated_gain_nano=%d actual_gain_nano=%d amount_usd=%s usd_per_ton=%s body_hash=%s fee_cap_nano=%d used_nano=%d platform_storage_nano=%d charged_usd=%s\n",
		*idx, r.State, r.Recipient, r.SentNano, r.EstimatedGainNano, r.ActualGainNano, r.AmountUsd.StringFixed(2), r.UsdPerTon, r.PayoutSignature, r.FeeCapNano, r.UsedFeeNano, r.PlatformStorageNano, r.ChargedUsd.StringFixed(2))
	if r.AssetId == chainassets.TONDepositTestUSDT {
		fmt.Printf("asset=%s net_token_atoms=%d usd_per_token=%s estimated_funding_nano=%d actual_funding_nano=%d\n", r.AssetId, r.NetTokenAtoms, r.UsdPerToken, r.EstimatedFundingNano, r.ActualFundingNano)
	}
	if r.TonIntentId.Valid {
		var fee, bearer, operator, reason, proof string
		if err = db.QueryRowContext(ctx, `SELECT COALESCE(CAST(actual_nano AS CHAR),'pending'),fee_bearer,operator_name,decision_reason,COALESCE(failure_json,'')
 FROM merchant_ton_settlement_attempt WHERE intent_id=? AND settlement_id=?`, r.TonIntentId.Int64, r.Id).Scan(&fee, &bearer, &operator, &reason, &proof); err != nil {
			return err
		}
		fmt.Printf("network_fee_nano=%s bearer=%s operator=%q reason=%q failure=%s\n", fee, bearer, operator, reason, proof)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
