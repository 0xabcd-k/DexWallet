// Command treasury_move_nile acts on a single reviewed internal transfer.
// It has no arbitrary recipient, free-form message or replacement-signature API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/config"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/ethereum/go-ethereum/crypto"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("config", "api/etc/platform.yaml", "same local configuration as P07")
	action := flag.String("action", "inspect", "inspect, sign or recover")
	idx := flag.String("idx", "", "reviewed transfer idx")
	keyPath := flag.String("key-file", "", "dedicated TRON Nile source hex key (sign only)")
	gas := flag.Int64("max-fee-sun", 0, "operator network burn ceiling in sun")
	hash := flag.String("txid", "", "original transaction hash required for recover")
	flag.Parse()

	if *idx == "" || (*action == "sign") != (*keyPath != "") || (*action == "recover") != (*hash != "") ||
		(*action == "sign" && *gas <= 0) || (*action != "inspect" && *action != "sign" && *action != "recover") {
		return errors.New("require idx and one action: inspect, sign with source key and fee cap, or recover with original hash")
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	if c.Mode != "dev" || c.Environment != "local" || c.Backoffice == nil {
		return errors.New("local TRON Nile backoffice only")
	}
	if _, err = testenv.ValidateDSN(c.MySQL.DSN, "deposit-credit"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	d, err := svc.NewServiceContext(ctx, c)
	if err != nil {
		return err
	}
	defer d.Close()
	moves := d.Backoffice.NileMoves()
	var r bo.TreasuryMove
	switch *action {
	case "sign":
		key, e := crypto.LoadECDSA(*keyPath)
		if e != nil {
			return errors.New("invalid Nile source key file")
		}
		defer key.D.SetInt64(0)
		r, err = moves.Sign(ctx, d.ChainAssets, c.TreasuryAddresses(chainassets.TRONNile), *idx, key, *gas)
	case "recover":
		r, err = moves.Advance(ctx, d.ChainAssets, *idx, *hash)
	case "inspect":
		r, err = moves.Find(ctx, *idx)
	}
	if err != nil {
		return err
	}
	fmt.Printf("idx=%s state=%s purpose=%s source=%s target=%s asset=%s atoms=%s budget_sun=%d estimated_sun=%d txid=%s", *idx, r.State, r.Purpose, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.FeeCapSun, r.EstimatedFeeSun, r.PayoutSignature)
	if r.FinishedAt.Valid {
		fmt.Printf(" actual_fee_sun=%d", r.ActualFeeSun.Int64)
	}
	fmt.Println()
	return nil
}
