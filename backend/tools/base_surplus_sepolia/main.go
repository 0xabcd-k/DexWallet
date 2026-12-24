// Isolated Base Sepolia ETH and USDC overpayment refunds. Never reads a payer key.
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
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/ethereum/go-ethereum/crypto"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, sign-accepted or step")
	incoming := flag.String("incoming", "", "original Base Sepolia transaction hash")
	logIndex := flag.Int("log-index", -1, "original USDC Transfer log index, omit for native ETH")
	idx := flag.String("quote-idx", "", "exact wallet-approved quote for sign-accepted or step")
	hash := flag.String("outgoing", "", "exact signed transfer hash for step")
	file := flag.String("sponsor-key-file", "", "dedicated Sepolia sponsor hex key file for sign-accepted")
	max := flag.String("max-fee-wei", "", "operator fee ceiling for sign-accepted")
	flag.Parse()
	signing := *action == "sign-accepted"
	if *incoming == "" || signing != (*file != "") || signing != (*max != "") || (*action == "step") != (*hash != "") || (*action == "inspect") != (*idx == "") {
		return errors.New("incoming hash required, use inspect first, only sign-accepted requires a sponsor key and fee ceiling")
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=137 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=137 required")
	}
	svc := bo.NewSepoliaSurplusReturns(db)
	row, err := svc.Inspect(ctx, *incoming, *logIndex)
	if err != nil {
		return err
	}
	if *action == "inspect" {
		return json.NewEncoder(os.Stdout).Encode(row)
	}
	if row.QuoteIdx != *idx {
		return errors.New("quote changed, inspect original transaction")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: "https://sepolia.base.org"}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	switch *action {
	case "sign-accepted":
		if row.State != bo.SurplusAuthorized {
			return errors.New("a current wallet authorization is required")
		}
		limit, ok := new(big.Int).SetString(*max, 10)
		if !ok || limit.Sign() <= 0 || limit.BitLen() > 256 {
			return errors.New("positive operator limit in wei required")
		}
		raw, e := os.ReadFile(*file)
		if e != nil {
			return e
		}
		defer clear(raw)
		key, e := crypto.HexToECDSA(strings.TrimPrefix(strings.TrimSpace(string(raw)), "0x"))
		if e != nil {
			return errors.New("invalid sponsor key")
		}
		defer key.D.SetInt64(0)
		row, err = svc.Sign(ctx, chain, *idx, key, limit)
	case "step":
		row, err = svc.Step(ctx, chain, *idx, *hash)
	default:
		return errors.New("invalid action")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(row)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
