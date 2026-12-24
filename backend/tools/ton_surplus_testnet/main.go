// Isolated TON Testnet overpayment refunds. Never reads a payer key.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type observedPair struct {
	*chainassets.Service
	senderTx, recipientTx string
}

func (o observedPair) ReadTONSendEvidence(ctx context.Context, network, body string) (chainassets.TONEvidence, error) {
	return o.ReadTONNativePair(ctx, o.senderTx, o.recipientTx)
}

func (o observedPair) ReadTONJettonWithdrawalEvidence(ctx context.Context, body, recipient string) (chainassets.TONEvidence, error) {
	return o.ReadTONJettonPair(ctx, o.senderTx, o.recipientTx, recipient)
}

func run() error {
	action := flag.String("action", "inspect", "inspect, sign-accepted or step")
	incoming := flag.String("incoming", "", "original TON Testnet collection transaction hash")
	checkOnly := flag.Bool("check-only", false, "only observe the signed TON body with step")
	idx := flag.String("quote-idx", "", "exact wallet-approved quote for sign-accepted or step")
	hash := flag.String("outgoing", "", "exact signed body hash for step")
	file := flag.String("sponsor-key-file", "", "dedicated V4R2 sponsor seed file for sign-accepted")
	max := flag.Int64("max-fee-nano", 0, "operator fee ceiling for sign-accepted")
	senderTx := flag.String("sender-tx", "", "TON Testnet sender transaction hash, check-only")
	recipientTx := flag.String("recipient-tx", "", "TON Testnet recipient transaction hash, check-only")
	flag.Parse()
	if (*senderTx != "" || *recipientTx != "") && (!*checkOnly || *senderTx == "" || *recipientTx == "") {
		return errors.New("supply both transaction hashes with step -check-only")
	}
	signing := *action == "sign-accepted"
	if *checkOnly && *action != "step" || *incoming == "" || signing != (*file != "") || signing != (*max != 0) || (*action == "step") != (*hash != "") || (*action == "inspect") != (*idx == "") {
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
	if err = db.QueryRowContext(ctx, "SELECT version>=139 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=139 required")
	}
	svc := bo.NewTestnetTONSurplusReturns(db)
	row, err := svc.Inspect(ctx, *incoming)
	if err != nil {
		return err
	}
	if *action == "inspect" {
		return json.NewEncoder(os.Stdout).Encode(row)
	}
	if row.QuoteIdx != *idx {
		return errors.New("quote changed, inspect original transaction")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: chainassets.TONDepositTestMaster, URL: "https://testnet.toncenter.com", APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	switch *action {
	case "sign-accepted":
		if row.State != bo.SurplusAuthorized {
			return errors.New("a current wallet authorization is required")
		}
		key, e := withdrawalprobe.ReadTONTestKey(*file)
		if e != nil {
			return e
		}
		defer clear(key)
		row, err = svc.Sign(ctx, chain, *incoming, *idx, key, *max, "https://testnet.tonapi.io")
	case "step":
		var observer bo.TONSurplusNode = chain
		if *senderTx != "" {
			observer = observedPair{chain, *senderTx, *recipientTx}
		}
		row, err = svc.Step(ctx, observer, *incoming, *idx, *hash, *checkOnly)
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
