// Operate one approved TON or project USDT refund against the isolated Testnet database.
// Signing commits a single attempt. Only an explicit send can broadcast its wire.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/testenv"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
	"github.com/xssnick/tonutils-go/ton/wallet"
)

func run() error {
	action := flag.String("action", "inspect", "inspect, sign, send, recover, assess or retry")
	idx := flag.String("refund-idx", "", "approved TON refund idx")
	hash := flag.String("hash", "", "current signed body hash for send, recover, assess or retry")
	file := flag.String("sponsor-key-file", "", "dedicated Testnet JSON file with PlatformMnemonic for sign or retry")
	seqno := flag.Uint64("seqno", math.MaxUint64, "expected W5 sequence for signing")
	var limit bo.TONRefundLimit
	flag.StringVar(&limit.Sender, "sender", "", "expected Testnet W5 platform raw address")
	flag.StringVar(&limit.Recipient, "recipient", "", "expected original W5 payer raw address")
	flag.Int64Var(&limit.PrincipalNano, "principal-nano", 0, "expected principal in nanoton")
	flag.Int64Var(&limit.PrincipalUSDTAtoms, "principal-usdt-atoms", 0, "expected project USDT principal in millionths")
	flag.Int64Var(&limit.MaxFundingNano, "max-funding-nano", 0, "separate Jetton wallet funding limit in nanoton")
	flag.Int64Var(&limit.MaxFeeNano, "max-fee-nano", 0, "operator limit on remaining authorized nanoton")
	var d bo.TONRefundDecision
	flag.StringVar(&d.Bearer, "responsibility", "", "merchant or platform")
	flag.StringVar(&d.Operator, "operator", "", "reviewer of the finalized failure")
	flag.StringVar(&d.Reason, "evidence", "", "reason for the failure decision")
	flag.Parse()
	signing := *action == "sign" || *action == "retry"
	if *idx == "" || signing != (*file != "") || (*action == "sign" || *action == "inspect") != (*hash == "") {
		return errors.New("refund idx required, signing file only for sign/retry and current body hash for send/recover/assess/retry")
	}
	if signing && (*seqno >= math.MaxUint32 || limit.Sender == "" || limit.Recipient == "" || (limit.PrincipalNano > 0) == (limit.PrincipalUSDTAtoms > 0) || limit.MaxFeeNano <= 0 || limit.MaxFundingNano < 0) {
		return errors.New("pin sender, recipient, principal-nano or principal-usdt-atoms, max-funding-nano, max-fee-nano and seqno before signing")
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
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var ready bool
	if err = db.QueryRowContext(ctx, "SELECT version>=115 AND dirty=0 FROM schema_migrations_business").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("clean business schema >=115 required")
	}
	svc, err := bo.NewTestnetTONPayouts(db, os.Getenv("DEXWALLET_ID_SECRET"))
	if err != nil {
		return err
	}
	r, err := svc.FindTONRefund(ctx, *idx)
	if err != nil {
		return err
	}
	switch *action {
	case "inspect":
	case "assess":
		r, err = svc.AssessTONRefund(ctx, *idx, *hash, d)
	case "sign", "retry", "send", "recover":
		config := chainassets.Config{Timeout: 30 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com"}}}
		if r.PrincipalUsdtAtoms > 0 {
			config.Networks[0].TestUSDTContract = chainassets.TONDepositTestMaster
		}
		if *action != "recover" {
			// Preflight only uses the W5 route. Never fetch or apply a new dollar price.
			now := time.Now().Unix()
			config.DepositQuotes = &chainassets.DepositQuoteConfig{Version: "refund-locked", AsOf: now - 1, ValidUntil: now + 300,
				Assets:    []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: r.UsdPerTon, EstimatedGas: decimal.New(r.FeeCapNano, -9).String()}},
				TONNative: &chainassets.TONDepositFeeConfig{PlatformWallet: r.Sender, TonAPIURL: "https://testnet.tonapi.io"}}
			if r.PrincipalUsdtAtoms > 0 {
				prices := config.DepositQuotes
				prices.TONTestUSDT = prices.TONNative
				prices.Assets = append(prices.Assets, chainassets.DepositQuoteRate{AssetID: chainassets.TONDepositTestUSDT, USDPerCoin: r.UsdPerUsdt, EstimatedGas: prices.Assets[0].EstimatedGas})
			}
		}
		node, e := chainassets.New(config, nil)
		if e != nil {
			return e
		}
		defer node.Close()
		if !signing {
			r, err = svc.AdvanceTONRefund(ctx, node, *idx, *hash, *action == "send")
			break
		}
		limit.Seqno = uint32(*seqno)
		raw, e := os.ReadFile(*file)
		if e != nil {
			return e
		}
		defer clear(raw)
		var keys struct{ PlatformMnemonic []string }
		if e = json.Unmarshal(raw, &keys); e != nil {
			return errors.New("invalid Testnet signer file")
		}
		key, e := wallet.SeedToPrivateKey(keys.PlatformMnemonic, "", false)
		if e != nil {
			return errors.New("invalid Testnet signing key")
		}
		defer clear(key)
		r, err = svc.SignTONRefund(ctx, node, *idx, *hash, key, limit)
	default:
		return errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	charged := "unsettled"
	if r.ChargedFeeUsd.Valid {
		charged = r.ChargedFeeUsd.Decimal.StringFixed(2)
	}
	fmt.Printf("refund_idx=%s state=%s payment=%s sender=%s recipient=%s balance_usd=%s principal_nano=%d principal_usdt_atoms=%d usd_per_usdt=%s funding_cap_nano=%d funding_nano=%d usd_per_ton=%s principal_usd=%s fee_cap_nano=%d merchant_nano=%d charged_fee_usd=%s body_hash=%s receive_hash=%s\n",
		*idx, r.State, r.PaymentHash, r.Sender, r.Recipient, r.BalanceUsd.StringFixed(2), r.PrincipalNano, r.PrincipalUsdtAtoms, r.UsdPerUsdt, r.FundingCapNano, r.FundingNano, r.UsdPerTon, r.PrincipalUsd.StringFixed(2), r.FeeCapNano, r.MerchantNano, charged, r.BodyHash, r.ReceiveHash.String)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
