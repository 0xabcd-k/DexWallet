// Local Base Sepolia operator. Never accepts payer keys or a destination address.
package main

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/ethereum/go-ethereum/crypto"
)

func run() error {
	attempt := flag.String("attempt", "", "approved shortfall attempt idx")
	file := flag.String("sponsor-key-file", "", "dedicated Base Sepolia CLI key for initial signing only")
	limit := flag.String("max-fee-wei", "", "maximum authorized total network fee in wei")
	rpc := flag.String("rpc", "https://sepolia.base.org", "trusted Base Sepolia RPC, native ETH requires callTracer")
	flag.Parse()
	cap, ok := new(big.Int).SetString(*limit, 10)
	if len(*attempt) != 32 || *file == "" && *limit != "" || *file != "" && (!ok || cap.Sign() <= 0 || cap.BitLen() > 256) {
		return errors.New("provide a Base attempt and, only for signing, a key file and fee ceiling")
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
	if err = db.QueryRowContext(ctx, "SELECT version>=145 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=145 required")
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.BaseSepolia, URL: *rpc}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	var key *ecdsa.PrivateKey
	if *file != "" {
		key, err = crypto.LoadECDSA(*file)
		if err != nil {
			return err
		}
	}
	state, err := bo.NewBaseSepoliaShortfalls(db).StepBase(ctx, chain, *attempt, key, cap)
	fmt.Println("shortfall", *attempt, state)
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
