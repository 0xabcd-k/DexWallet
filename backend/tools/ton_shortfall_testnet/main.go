// Local TON Testnet operator. Never accepts payer keys or a destination address.
package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/ton/wallet"
)

type operator struct {
	*chainassets.Service
}

func (n operator) CheckTONDeposit(ctx context.Context, q chainassets.DepositPreview, u, p []byte) error {
	return n.RecheckTONRelay(ctx, q, u, p, chainassets.TONDepositFeeConfig{PlatformWallet: q.Recipient, TonAPIURL: "https://testnet.tonapi.io"})
}

func run() error {
	attempt := flag.String("attempt", "", "approved shortfall attempt idx")
	file := flag.String("platform-phrase-file", "", "dedicated W5 test mnemonic for initial signing only")
	cap := flag.Int64("max-fee-nano", 0, "operator fee limit")
	flag.Parse()
	if len(*attempt) != 32 || (*file != "") != (*cap > 0) {
		return errors.New("provide an attempt and, only for signing, a TON Testnet key file and fee ceiling")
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
	if err = db.QueryRowContext(ctx, "SELECT version>=146 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=146 required")
	}
	node, err := chainassets.New(chainassets.Config{Timeout: 20 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, TestUSDTContract: chainassets.TONDepositTestMaster, URL: "https://testnet.toncenter.com"}}}, nil)
	if err != nil {
		return err
	}
	defer node.Close()
	var key ed25519.PrivateKey
	if *file != "" {
		raw, e := os.ReadFile(*file)
		if e != nil {
			return e
		}
		defer clear(raw)
		key, e = wallet.SeedToPrivateKey(strings.Fields(string(raw)), "", false)
		if e != nil {
			return e
		}
		defer clear(key)
	}
	state, err := bo.NewTONTestnetShortfalls(db).StepTON(ctx, operator{node}, *attempt, key, *cap)
	fmt.Println("shortfall", *attempt, state)
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
