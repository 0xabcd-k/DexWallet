// Command treasury_move_ton acts on a single reviewed internal transfer.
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
	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/svc"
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
	keyPath := flag.String("key-file", "", "dedicated TON Testnet source hex seed (sign only)")
	gas := flag.Int64("max-fee-nano", 0, "operator fee and funding ceiling in nanoton")
	hash := flag.String("body-hash", "", "original signed body hash required for recover")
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
		return errors.New("local TON Testnet backoffice only")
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
	moves := d.Backoffice.TONMoves()
	var r bo.TreasuryMove
	switch *action {
	case "sign":
		key, e := withdrawalprobe.ReadTONTestKey(*keyPath)
		if e != nil {
			return errors.New("invalid TON source key file")
		}
		defer clear(key)
		r, err = moves.Sign(ctx, d.ChainAssets, c.TreasuryAddresses(chainassets.TONTestnet), *idx, key, *gas)
	case "recover":
		r, err = moves.Advance(ctx, d.ChainAssets, *idx, *hash)
	case "inspect":
		r, err = moves.Find(ctx, *idx)
	}
	if err != nil {
		return err
	}
	fmt.Printf("idx=%s state=%s purpose=%s source=%s target=%s asset=%s atoms=%s budget_nano=%d estimated_fee_nano=%d estimated_funding_nano=%d estimated_gain_nano=%d body-hash=%s", *idx, r.State, r.Purpose, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.FeeCapNano, r.EstimatedFeeNano, r.EstimatedFundingNano, r.EstimatedGainNano, r.PayoutSignature)
	if r.FinishedAt.Valid {
		fmt.Printf(" actual_fee_nano=%d storage_nano=%d funding_nano=%d gain_nano=%d", r.ActualFeeNano.Int64, r.StorageNano, r.FundedNano, r.ActualGainNano)
	}
	fmt.Println()
	return nil
}
