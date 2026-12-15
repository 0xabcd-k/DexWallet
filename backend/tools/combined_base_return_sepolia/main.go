// Inspect, review and recover a separate Base receipt after a cancelled split payment.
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
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func run() error {
	mode := flag.String("action", "inspect", "record, inspect, review, sign, recover, assess or retry")
	incoming := flag.String("incoming", "", "original separate Base Sepolia transaction hash")
	outgoing := flag.String("refund", "", "final failed refund hash for assess or retry")
	responsibility := flag.String("responsibility", "", "payer or platform for the independent payment")
	operator := flag.String("operator", "", "reviewer")
	reason := flag.String("evidence", "", "reason for the decision")
	decision := flag.String("decision", "", "ordinary or platform_fault for a failed refund")
	amount := flag.String("wei", "", "exact ETH amount to return in wei")
	usdc := flag.String("usdc-atoms", "", "exact USDC amount to return in millionths")
	budget := flag.String("max-fee-wei", "", "operator fee limit on this attempt")
	keyfile := flag.String("sponsor-key-file", "", "testnet hex private key for sign or retry only")
	rpc := flag.String("rpc", "https://sepolia.base.org", "trusted Base Sepolia endpoint")
	history := flag.String("trace-rpc", "https://base-testnet.api.pocket.network", "Base Sepolia receipt and full call tracer")
	flag.Parse()
	sign := *mode == "sign" || *mode == "retry"
	if len(*incoming) != 66 || sign != (*keyfile != "") || ((*mode == "assess" || *mode == "retry") != (*outgoing != "")) {
		return errors.New("invalid action arguments: require incoming hash, signing key only for sign/retry and failed hash only for assess/retry")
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=94 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=94 required")
	}
	conn, tx := sqlx.NewSqlConnFromDB(db), transaction.New(db)
	ledger := account.New(am.NewUserAccountModel(conn))
	service := deposit.NewBaseReturns(conn, tx, ledger)
	endpoint := *rpc
	if *mode == "record" {
		endpoint = *history
	}
	node, err := chainassets.New(chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: endpoint}}}, nil)
	if err != nil {
		return err
	}
	defer node.Close()
	receipts := chainreceipt.NewBase(conn, tx, node)
	switch *mode {
	case "record":
		_, err = receipts.RecordCombinedBaseReturn(ctx, *incoming)
	case "review":
		err = service.Review(ctx, *incoming, *responsibility, *operator, *reason)
	case "assess":
		if strings.TrimSpace(*operator) == "" || strings.TrimSpace(*reason) == "" {
			return errors.New("operator and evidence required")
		}
		err = service.AssessFailure(ctx, *incoming, *outgoing, *decision, *operator+" - "+*reason)
	case "sign", "retry", "recover":
		r, e := service.Find(ctx, *incoming)
		if e != nil {
			return e
		}
		send, e := chainsend.NewBase(conn, r.Collector, node, receipts)
		if e != nil {
			return e
		}
		send.WithChangeSettlement(deposit.NewBaseExecution(conn, tx, ledger, node).SettleMerchantChange)
		if sign {
			cap, ok := new(big.Int).SetString(*budget, 10)
			if !ok || cap.Sign() <= 0 {
				return errors.New("positive operator fee budget required")
			}
			raw, e := os.ReadFile(*keyfile)
			if e != nil {
				return e
			}
			defer clear(raw)
			key, e := crypto.HexToECDSA(strings.TrimPrefix(strings.TrimSpace(string(raw)), "0x"))
			if e != nil {
				return errors.New("invalid Base test key")
			}
			_, err = service.Sign(ctx, node, send, deposit.BaseReturnLimits{IncomingHash: *incoming, PreviousHash: *outgoing, AmountWei: *amount, USDCAtoms: *usdc, MaxFeeWei: cap}, key)
		} else {
			_, err = service.Observe(ctx, send, *incoming)
		}
	case "inspect":
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	r, err := service.Find(ctx, *incoming)
	if err != nil {
		return err
	}
	fmt.Printf("incoming=%s eligibility=%s from=%s asset=%s amount_atoms=%s responsibility=%s authorized=%v limit_wei=%s used_wei=%s returned=%v charged_usd=%v\n", r.Hash, r.Eligibility, r.From, r.AssetID, r.Amount, r.Responsibility, r.AuthorizedAt.Valid, r.FeeCapWei, r.UsedWei, r.ReturnedAt.Valid, r.ChargedUsd)
	attempts, err := service.Attempts(ctx, r)
	if err != nil {
		return err
	}
	for _, p := range attempts {
		fmt.Printf("refund=%s state=%s fee_wei=%s decision=%s\n", p.Hash, p.State, p.Cost, p.Decision)
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
