// Command treasury_move_devnet acts on a single reviewed internal transfer.
// It has no arbitrary recipient, free-form message or replacement-signature API.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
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
	keyPath := flag.String("key-file", "", "dedicated Devnet source CLI key (sign only)")
	gas := flag.Int64("max-fee-lamports", 0, "operator network fee ceiling")
	funding := flag.Int64("max-funding-lamports", 0, "separate operator ATA funding ceiling")
	signature := flag.String("signature", "", "original signature required for recover")
	flag.Parse()
	if *idx == "" || (*action == "sign") != (*keyPath != "") || (*action == "recover") != (*signature != "") ||
		(*action == "sign" && (*gas <= 0 || *funding < 0)) || (*action != "inspect" && *action != "sign" && *action != "recover") {
		return errors.New("require idx and one action: inspect, sign with source key and fee cap, or recover with original signature")
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	if c.Mode != "dev" || c.Environment != "local" || c.Backoffice == nil {
		return errors.New("local Devnet backoffice only")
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
	moves := d.Backoffice.SolMoves()
	var r bo.TreasuryMove
	switch *action {
	case "sign":
		raw, e := os.ReadFile(*keyPath)
		if e != nil {
			return e
		}
		defer clear(raw)
		var key ed25519.PrivateKey
		if json.Unmarshal(raw, &key) != nil {
			return errors.New("invalid source key file")
		}
		defer clear(key)
		r, err = moves.Sign(ctx, d.ChainAssets, c.TreasuryAddresses(chainassets.SolanaDevnet), *idx, key, *gas, *funding)
	case "recover":
		r, err = moves.Advance(ctx, d.ChainAssets, *idx, *signature)
	case "inspect":
		r, err = moves.Find(ctx, *idx)
	}
	if err != nil {
		return err
	}
	fmt.Printf("idx=%s state=%s purpose=%s source=%s target=%s asset=%s atoms=%s fee_cap_lamports=%d funding_cap_lamports=%d signature=%s", *idx, r.State, r.Purpose, r.Sender, r.Recipient, r.AssetId, r.AmountAtoms, r.FeeLamports, r.FundingLamports, r.PayoutSignature)
	if r.FinishedAt.Valid {
		fmt.Printf(" actual_fee_lamports=%d funded_lamports=%d", r.ActualFeeLamports, r.FundedLamports)
	}
	fmt.Println()
	return nil
}
