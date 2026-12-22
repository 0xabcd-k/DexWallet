//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/withdrawalprobe"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/shopspring/decimal"
)

func tonMerchantBalances(t *testing.T, db *sql.DB, payable, held string, principal, fees int) {
	t.Helper()
	var ok bool
	err := db.QueryRow(`SELECT balance_usd=? AND settlement_held_usd=? AND refund_held_usd=0 AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_ton_settlement')=? AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_ton_settlement_fee')=? AND
 (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable WHERE merchant_id=1`, payable, held, principal, fees).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected payable %s held %s principal vouchers %d fee vouchers %d: %v", payable, held, principal, fees, err)
	}
}

// The sender and recipient are dedicated project test wallets. A new marker
// file is required before broadcasting a single TON Testnet payment.
func TestMerchantTONSettlementLive(t *testing.T) {
	marker := os.Getenv("DEXWALLET_TEST_TON_SETTLEMENT_HASH_FILE")
	if marker == "" {
		t.Skip("explicit TON test transfer only")
	}
	runTONMerchantLive(t, marker, false)
}

func TestMerchantTONUSDTSettlementLive(t *testing.T) {
	marker := os.Getenv("DEXWALLET_TEST_TON_USDT_SETTLEMENT_HASH_FILE")
	if marker == "" {
		t.Skip("explicit TON test USDT transfer only")
	}
	runTONMerchantLive(t, marker, true)
}

func runTONMerchantLive(t *testing.T, marker string, token bool) {
	t.Helper()
	const sender = "0:946a8fab314a8d2b92104dc2f3a8253bc6ccbdf7a964148ab895d6faa6bf2212"
	recipient := "0:0a8aa130219132959f7fe5096918597273462b12d12a2c51175844263b285e53"
	pub := "ad717fcbf82906341200620945abcec7bfb2bb60a3b3da5f2990b5344a680fbe"
	name, asset, master := "ton_m_live", chainassets.TONTestnetNative, ""
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.TONTestnetNative, USDPerCoin: "1000", EstimatedGas: "0"}}
	if token {
		name, asset, master = "ton_usdt_m_live", chainassets.TONDepositTestUSDT, chainassets.TONDepositTestMaster
		recipient = "0:6e72cdea8ca9271c0a7d073b8fc4a73c1ba6c88b6addd65d89019795ff70f9dd"
		pub = "550e737009b9087e9667aa25decef8536364e28374a8c64bc2f7f2dfddb6128c"
		rates[0].USDPerCoin = "200"
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: asset, USDPerCoin: "1000", EstimatedGas: "0"})
	}
	ctx, db, ledger, s, _ := settlementTreasuryFixture(t, name, true, sender, asset)
	seedSettlementPayable(t, ctx, db, ledger, s, asset, recipient)
	now := time.Now().Unix()
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{{Network: chainassets.TONTestnet, URL: "https://testnet.toncenter.com", TestUSDTContract: master, APIKey: os.Getenv("DEXWALLET_CHAIN_TON_TESTNET_API_KEY")}},
		DepositQuotes: &chainassets.DepositQuoteConfig{Version: "ton-settlement-test", AsOf: now - 10, ValidUntil: now + 600, Assets: rates}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	defer chain.Close()
	id, q, r := submitSettlementWithKey(t, ctx, s, chain, bo.SettlementConsent{FeePolicy: bo.SettlementPolicy(asset)}, pub)
	if r.Sender != sender || r.Recipient != recipient || r.AssetId != asset || r.TonPublicKey != pub {
		t.Fatal("unexpected TON destination", r)
	}
	if token {
		if r.UsdPerTon != "200" || r.UsdPerToken != "1000" || r.NetTokenAtoms != 9000 || r.FeeCapNano != 5000000 {
			t.Fatal("test USDT terms", r)
		}
		t.Logf("test USDT atoms=%d estimated_fee=%d estimated_funding=%d", r.NetTokenAtoms, r.EstimatedFeeNano, r.EstimatedFundingNano)
	} else if r.SentNano != 9000000 || r.FeeCapNano != 1000000 || r.UsdPerTon != "1000" {
		t.Fatal("unexpected TON settlement", r)
	}
	key, err := withdrawalprobe.ReadTONTestKey(os.Getenv("DEXWALLET_TEST_TON_SETTLEMENT_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	r, err = s.TONSettlements().Sign(ctx, chain, id, q, "", key, r.FeeCapNano, "https://testnet.tonapi.io")
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal("new body hash file required before broadcast", err)
	}
	_, err = f.WriteString(hash + "\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	t.Logf("signed settlement=%s body=%s sent=%d expected=%d estimated_fee=%d", id, hash, r.SentNano, r.EstimatedGainNano, r.EstimatedFeeNano)
	exec, err := bo.NewTONSettlements(db, strings.Repeat("i", 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		r, err = exec.Advance(ctx, chain, id, hash, false)
		if err == nil && r.State != bo.SettlementPaying {
			break
		}
		if err != nil && !errors.Is(err, chainreceipt.ErrUnconfirmed) && !errors.Is(err, chainsend.ErrOutcomeUnknown) {
			t.Log("original transaction", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("original TON pending", hash, err)
		case <-time.After(4 * time.Second):
		}
	}
	if r.State != bo.SettlementSettled || r.PayoutSignature != hash {
		t.Fatal(r)
	}

	debit := decimal.New(r.SentNano+min(r.NetworkFeeNano, r.FeeCapNano), -9).Mul(decimal.NewFromInt(1000)).Truncate(2)
	if token {
		actual := min(r.NetworkFeeNano+r.ActualFundingNano, r.FeeCapNano)
		if r.UsedFeeNano != actual || r.ActualGainNano != 0 {
			t.Fatal("incorrect USDT fees", r)
		}
		debit = decimal.NewFromInt(9).Add(decimal.New(actual, -9).Mul(decimal.NewFromInt(200))).Truncate(2)
		t.Logf("test USDT settled atoms=%d actual_funding=%d", r.NetTokenAtoms, r.ActualFundingNano)
	}
	if !debit.Equal(r.ChargedUsd) || !token && (r.ActualGainNano <= 0 || r.ActualGainNano > r.SentNano) {
		t.Fatal("incorrect settlement", r)
	}
	if again, e := exec.Advance(ctx, chain, id, hash, false); e != nil || again.PayoutSignature != hash || again.State != bo.SettlementSettled {
		t.Fatal("replay", e)
	}
	tonMerchantBalances(t, db, decimal.RequireFromString("12.50").Sub(debit).StringFixed(2), "0", 1, 0)
	var attempts int
	var receipt string
	if err = db.QueryRow("SELECT attempts,recovery_receipt_hash FROM chain_send_intent WHERE body_hash=? AND recovery_state='confirmed'", hash).Scan(&attempts, &receipt); err != nil || attempts != 1 || receipt == "" {
		t.Fatal("broadcast count", attempts, err)
	}
	t.Logf("receipt=%s actual_gain=%d sending_fee=%d storage=%d charged_usd=%s released_usd=%s", receipt, r.ActualGainNano, r.NetworkFeeNano, r.PlatformStorageNano, r.ChargedUsd, decimal.NewFromInt(10).Sub(debit))
}
