// Local Devnet operator. Never accepts payer keys or a destination address.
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
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, quote, sign, sign-accepted or step")
	var k bo.SurplusKey
	flag.StringVar(&k.Signature, "incoming", "", "original Devnet signature")
	flag.IntVar(&k.Instruction, "instruction", 0, "original Solana transfer instruction")
	sponsor := flag.String("sponsor", "", "public fee payer for quote")
	file := flag.String("sponsor-key-file", "", "dedicated Devnet CLI key file for signing only")
	walletSignature := flag.String("wallet-signature", "", "original wallet's detached base58 signature of the quoted message")
	until := flag.Int64("valid-until", 0, "quoted Unix deadline")
	mint := flag.String("test-usdt-mint", "", "expected Devnet project mint for test USDT signing")
	fundingCap := flag.Int64("max-funding-lamports", 0, "separate ATA funding limit for a token refund")
	cap := flag.Int64("max-fee-lamports", 0, "operator ceiling for this attempt")
	outgoing := flag.String("outgoing", "", "exact signed refund for step")
	flag.Parse()
	if k.Signature == "" || k.Instruction < 0 || (*action == "sign" || *action == "sign-accepted") != (*file != "") {
		return errors.New("incoming transfer required; only signing actions require a sponsor key")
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
	if err = db.QueryRowContext(ctx, "SELECT version>=135 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=135 required")
	}
	service := bo.NewDevnetSurplusReturns(db)
	chain, err := chainassets.New(chainassets.Config{Timeout: 12 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, TestUSDTContract: *mint, URL: "https://api.devnet.solana.com"}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	var result bo.SurplusView
	switch *action {
	case "inspect":
		result, err = service.Find(ctx, k)
	case "quote":
		q, e := service.Quote(ctx, chain, k, *sponsor)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(struct {
			bo.SurplusQuote
			Message string
		}{q, q.Message()})
	case "sign", "sign-accepted":
		if *cap <= 0 {
			return errors.New("operator fee ceiling required")
		}
		if *action == "sign" && (*walletSignature == "" || *until <= 0) {
			return errors.New("detached signature and deadline required")
		}
		if *action == "sign-accepted" && (*walletSignature != "" || *until != 0) {
			return errors.New("use only the approval stored by the App")
		}
		raw, e := os.ReadFile(*file)
		if e != nil {
			return e
		}
		defer clear(raw)
		var key ed25519.PrivateKey
		if json.Unmarshal(raw, &key) != nil {
			return errors.New("invalid Devnet CLI key file")
		}
		defer clear(key)
		if *action == "sign-accepted" {
			result, err = service.SignAccepted(ctx, chain, k, key, *cap, *fundingCap)
		} else {
			result, err = service.Sign(ctx, chain, k, key, *until, *cap, *walletSignature)
		}
	case "step":
		result, err = service.Step(ctx, chain, k, *outgoing)
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
