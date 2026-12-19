// Operate a reviewed Base Sepolia merchant refund. The recipient, principal,
// exchange rate and merchant authorization always come from the approved order.
package main

import (
	"context"
	"database/sql"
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
	action := flag.String("action", "inspect", "inspect, sign, recover, assess or retry")
	idx := flag.String("refund-idx", "", "merchant Base refund idx")
	hash := flag.String("hash", "", "current payout hash for recover, assess or retry")
	file := flag.String("sponsor-key-file", "", "dedicated Sepolia sponsor hex key file for sign or retry")
	budget := flag.String("max-fee-wei", "", "operator fee limit for this attempt")
	rpc := flag.String("rpc", "https://sepolia.base.org", "trusted Base Sepolia RPC")
	var decision bo.BaseRefundDecision
	flag.StringVar(&decision.Bearer, "responsibility", "", "merchant or platform for a finalized failure")
	flag.StringVar(&decision.Operator, "operator", "", "reviewer of the failure evidence")
	flag.StringVar(&decision.Reason, "evidence", "", "reason for the decision")
	flag.Parse()
	signing := *action == "sign" || *action == "retry"
	if *idx == "" || signing != (*file != "") || signing != (*budget != "") || (*action == "sign" || *action == "inspect") != (*hash == "") {
		return errors.New("refund idx required, key file and fee ceiling only for sign/retry, current payout hash for recover/assess/retry")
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
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=113 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=113 required")
	}
	svc, err := bo.NewSepoliaBasePayouts(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	r, err := svc.Find(ctx, *idx)
	if err != nil {
		return err
	}
	switch *action {
	case "inspect":
	case "assess":
		r, err = svc.Assess(ctx, *idx, *hash, decision)
	case "sign", "retry", "recover":
		node, e := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: *rpc}}}, nil)
		if e != nil {
			return e
		}
		defer node.Close()
		if signing {
			limit, ok := new(big.Int).SetString(*budget, 10)
			if !ok || limit.Sign() <= 0 {
				return errors.New("positive operator fee limit required")
			}
			raw, e := os.ReadFile(*file)
			if e != nil {
				return e
			}
			defer clear(raw)
			key, e := crypto.HexToECDSA(strings.TrimPrefix(strings.TrimSpace(string(raw)), "0x"))
			if e != nil {
				return errors.New("invalid Sepolia sponsor key file")
			}
			r, err = svc.Sign(ctx, node, *idx, *hash, key, limit)
			break
		}
		for {
			r, err = svc.Advance(ctx, node, *idx, *hash)
			if err == nil && r.State != bo.BaseRefundPaying {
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
	charged := "unsettled"
	if r.ChargedFeeUsd.Valid {
		charged = r.ChargedFeeUsd.Decimal.StringFixed(2)
	}
	fmt.Printf("refund_idx=%s state=%s payment=%s recipient=%s asset=%s balance_usd=%s principal_atoms=%s usd_per_usdc=%s principal_usd=%s usd_per_eth=%s hash=%s fee_cap_wei=%s merchant_wei=%s charged_fee_usd=%s\n",
		*idx, r.State, r.PaymentHash, r.Recipient, r.AssetId, r.BalanceUsd.StringFixed(2), r.PrincipalAtoms, r.UsdPerUsdc, r.PrincipalUsd.StringFixed(2), r.UsdPerEth, r.PayoutHash, r.FeeCapWei, r.MerchantWei, charged)
	rows, err := db.QueryContext(ctx, `SELECT p.tx_hash,p.state,a.budget_wei,a.actual_wei,a.fee_bearer,a.operator_name,a.decision_reason,a.failure_json
 FROM merchant_base_refund_attempt a JOIN base_payout p ON p.id=a.payout_id WHERE a.refund_id=? ORDER BY p.id`, r.Id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tx, state, cap, bearer, reviewer, reason string
		var fee, proof sql.NullString
		if err = rows.Scan(&tx, &state, &cap, &fee, &bearer, &reviewer, &reason, &proof); err != nil {
			return err
		}
		fmt.Printf("hash=%s outcome=%s budget_wei=%s actual_wei=%s bearer=%s operator=%q reason=%q failure=%s\n", tx, state, cap, fee.String, bearer, reviewer, reason, proof.String)
	}
	return rows.Err()
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
