// sol_withdrawal_devnet authorizes one reviewed local withdrawal, or resumes its original signature.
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
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func run() error {
	path := flag.String("f", "api/etc/platform.yaml", "local App configuration, including the same quote source")
	idx := flag.String("order", "", "public withdrawal idx")
	action := flag.String("action", "", "authorize or step")
	recipient := flag.String("recipient", "", "expected recipient for authorization")
	total := flag.String("total-usd", "", "expected total USD with two decimals")
	assetID := flag.String("asset", chainassets.SolanaDevnetSOL, "expected Devnet withdrawal asset ID")
	keyFile := flag.String("sponsor-key-file", "", "dedicated Devnet CLI key for authorization only")
	flag.Parse()
	if *action != "step" && *action != "authorize" {
		return errors.New("choose authorize or step")
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	if c.Environment != "local" || c.Mode != "dev" {
		return errors.New("local/dev only")
	}
	if _, err = testenv.ValidateDSN(c.MySQL.DSN, "withdrawal"); err != nil {
		return err
	}
	codec, err := idcodec.New(c.IDSecret, idcodec.Withdrawal)
	if err != nil {
		return err
	}
	id, err := codec.Decode(*idx)
	if err != nil {
		return err
	}
	c.RocketMQ.Enabled, c.RocketMQ.Required = false, false
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	s, err := svc.NewServiceContext(ctx, c)
	if err != nil {
		return err
	}
	defer s.Close()
	var version int
	var dirty bool
	if err = s.DB.QueryRowContext(ctx, "SELECT version,dirty FROM schema_migrations_business").Scan(&version, &dirty); err != nil {
		return err
	}
	if dirty || version < 53 {
		return errors.New("clean business schema >=53 required")
	}
	conn := sqlx.NewSqlConnFromDB(s.DB)
	orders := model.NewUsdWithdrawalModel(conn)
	r, err := orders.FindOne(ctx, id)
	if err != nil {
		return err
	}
	payout, err := chainsend.NewSolana(conn, r.Sender, s.ChainAssets, s.ChainReceipts)
	if err != nil {
		return err
	}
	payout.WithWithdrawalSettlement(s.Withdrawals.SettleSolana, s.Withdrawals.FailSolana)
	if *action == "authorize" {
		if c.Withdrawal == nil || *recipient == "" || *total == "" || *keyFile == "" {
			return errors.New("enabled withdrawal, expected recipient, total USD and test key file required")
		}
		raw, err := os.ReadFile(*keyFile)
		if err != nil {
			return err
		}
		defer clear(raw)
		var key ed25519.PrivateKey
		if json.Unmarshal(raw, &key) != nil || len(key) != ed25519.PrivateKeySize {
			return errors.New("invalid Devnet CLI key")
		}
		defer clear(key)
		r, err = s.Withdrawals.AuthorizeAsset(ctx, id, *assetID, *recipient, *total, key, payout)
		if err != nil {
			return err
		}
	} else {
		if *keyFile != "" || r.Status != withdrawal.Executing && r.Status != withdrawal.Completed && r.Status != withdrawal.FailureReview && r.Status != withdrawal.Failed {
			return errors.New("step requires a previously signed withdrawal and no key")
		}
		if _, err = payout.Step(ctx, chainsend.SolanaWithdrawalKey(id)); err != nil {
			return err
		}
		r, err = orders.FindOne(ctx, id)
		if err != nil {
			return err
		}
	}
	fmt.Printf("order=%s status=%s usd=%s asset=%s net_atoms=%s fee_lamports=%s signature=%s\n", *idx, r.Status, r.TotalUsd.StringFixed(2), r.AssetId, r.NetAtoms, r.FeeAtoms, r.TxSignature)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
