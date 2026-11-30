// Package withdrawalprobe drives explicitly selected local testnet withdrawal orders.
package withdrawalprobe

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/config"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	model "github.com/0xabcd-k/DexWallet/backend/model/withdrawal"
	"github.com/0xabcd-k/DexWallet/backend/svc"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func Run(defaultAsset string) error {
	path := flag.String("f", "api/etc/platform.yaml", "local App configuration, including the same quote source")
	idx := flag.String("order", "", "public withdrawal idx")
	action := flag.String("action", "", "authorize or step")
	recipient := flag.String("recipient", "", "expected recipient for authorization")
	total := flag.String("total-usd", "", "expected total USD with two decimals")
	assetID := flag.String("asset", defaultAsset, "expected testnet withdrawal asset ID")
	keyFile := flag.String("sponsor-key-file", "", "dedicated testnet signing key file, authorize only")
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
	if dirty || version < 63 {
		return errors.New("clean business schema >=63 required")
	}
	conn := sqlx.NewSqlConnFromDB(s.DB)
	orders := model.NewUsdWithdrawalModel(conn)
	r, err := orders.FindOne(ctx, id)
	if err != nil {
		return err
	}
	if *action == "authorize" && r.AssetId != *assetID {
		return chainsend.ErrConflict
	}
	if *action == "authorize" {
		if c.Withdrawal == nil || *recipient == "" || *total == "" || *keyFile == "" {
			return errors.New("enabled withdrawal, expected recipient, total USD and test key file required")
		}
	} else if *keyFile != "" || !r.SolanaPayoutId.Valid && !r.BasePayoutId.Valid && !r.TronPayoutId.Valid && !r.TonIntentId.Valid {
		return errors.New("step requires a previously signed withdrawal and no key")
	}
	if r.AssetId == chainassets.TONTestnetNative || r.AssetId == chainassets.TONDepositTestUSDT {
		err = tonOrder(ctx, s, r, *action, *recipient, *total, *keyFile)
	} else if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		payout, e := chainsend.NewTRON(conn, r.Sender, s.ChainAssets, s.TRONReceipts)
		if e != nil {
			return e
		}
		payout.WithWithdrawalSettlement(s.Withdrawals.SettleNile)
		if *action == "authorize" {
			key, e := testECDSAKey(*keyFile)
			if e != nil {
				return e
			}
			defer key.D.SetInt64(0)
			_, err = s.Withdrawals.AuthorizeNile(ctx, id, *assetID, *recipient, *total, key, payout)
		} else {
			_, err = payout.Step(ctx, chainsend.TRONWithdrawalKey(id))
		}
	} else if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		payout, e := chainsend.NewBase(conn, r.Sender, s.ChainAssets, s.BaseReceipts)
		if e != nil {
			return e
		}
		payout.WithWithdrawalSettlement(s.Withdrawals.SettleBase)
		if *action == "authorize" {
			key, e := testECDSAKey(*keyFile)
			if e != nil {
				return e
			}
			defer key.D.SetInt64(0)
			_, err = s.Withdrawals.AuthorizeBase(ctx, id, *assetID, *recipient, *total, key, payout)
		} else {
			_, err = payout.Step(ctx, chainsend.BaseWithdrawalKey(id))
		}
	} else {
		payout, e := chainsend.NewSolana(conn, r.Sender, s.ChainAssets, s.ChainReceipts)
		if e != nil {
			return e
		}
		payout.WithWithdrawalSettlement(s.Withdrawals.SettleSolana, s.Withdrawals.FailSolana)
		if *action == "authorize" {
			raw, e := os.ReadFile(*keyFile)
			if e != nil {
				return e
			}
			defer clear(raw)
			var key ed25519.PrivateKey
			if json.Unmarshal(raw, &key) != nil || len(key) != ed25519.PrivateKeySize {
				return errors.New("invalid Devnet CLI key")
			}
			defer clear(key)
			_, err = s.Withdrawals.AuthorizeAsset(ctx, id, *assetID, *recipient, *total, key, payout)
		} else {
			_, err = payout.Step(ctx, chainsend.SolanaWithdrawalKey(id))
		}
	}
	if err != nil {
		return err
	}
	r, err = orders.FindOne(ctx, id)
	if err != nil {
		return err
	}
	feeLabel := "fee_lamports"
	if r.AssetId == chainassets.TONTestnetNative || r.AssetId == chainassets.TONDepositTestUSDT {
		feeLabel = "fee_budget_nanoton"
	} else if chainassets.IsBaseWithdrawalAsset(r.AssetId) {
		feeLabel = "fee_budget_wei"
	} else if chainassets.IsNileWithdrawalAsset(r.AssetId) {
		feeLabel = "fee_budget_sun"
	}
	fmt.Printf("order=%s status=%s usd=%s asset=%s net_atoms=%s %s=%s signature=%s\n", *idx, r.Status, r.TotalUsd.StringFixed(2), r.AssetId, r.NetAtoms, feeLabel, r.FeeAtoms, r.TxSignature)
	return nil
}

func testECDSAKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var h string
	if json.Unmarshal(raw, &h) != nil {
		return nil, errors.New("invalid test key file")
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(h, "0x"))
	if err != nil {
		return nil, errors.New("invalid test key")
	}
	return key, nil
}
