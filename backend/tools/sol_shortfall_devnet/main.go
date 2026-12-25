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
	attempt := flag.String("attempt", "", "approved shortfall attempt idx")
	file := flag.String("sponsor-key-file", "", "dedicated Devnet CLI key for initial signing only")
	cap := flag.Int64("max-fee-lamports", 0, "operator fee limit")
	flag.Parse()
	if len(*attempt) != 32 || (*file != "") != (*cap > 0) {
		return errors.New("provide an attempt and, only for signing, a Devnet key file and fee ceiling")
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
	// Reconstruct the original test mint from the stored request, even
	// when the current preview configuration has moved to another mint.
	var asset string
	if err = db.QueryRowContext(ctx, "SELECT q.asset_id FROM chain_receipt_shortfall h JOIN chain_receive_request q ON q.id=h.request_id WHERE h.attempt_idx=?", *attempt).Scan(&asset); err != nil {
		return err
	}
	var mint string
	if asset != chainassets.SolanaDevnetSOL && asset != chainassets.SolanaDevnetUSDC {
		var ok bool
		mint, ok = chainassets.SolanaTokenMint(asset)
		if !ok {
			return errors.New("unknown Devnet shortfall token")
		}
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 12 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.SolanaDevnet, TestUSDTContract: mint, URL: "https://api.devnet.solana.com"}}}, nil)
	if err != nil {
		return err
	}
	defer chain.Close()
	var key ed25519.PrivateKey
	if *file != "" {
		raw, e := os.ReadFile(*file)
		if e != nil {
			return e
		}
		defer clear(raw)
		if json.Unmarshal(raw, &key) != nil || len(key) != ed25519.PrivateKeySize {
			return errors.New("invalid Devnet CLI key file")
		}
		defer clear(key)
	}
	state, err := bo.NewDevnetSolShortfalls(db).Step(ctx, chain, *attempt, key, *cap)
	fmt.Println("shortfall", *attempt, state)
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
