//go:build integration

package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

func nileMerchantBalances(t *testing.T, db *sql.DB, payable, held string, principal, fees int) {
	t.Helper()
	var ok bool
	err := db.QueryRow(`SELECT balance_usd=? AND settlement_held_usd=? AND refund_held_usd=0 AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_nile_settlement')=? AND
 (SELECT COUNT(*) FROM ledger_voucher WHERE business_type='merchant_nile_settlement_fee')=? AND
 (SELECT COUNT(*) FROM merchant_order WHERE state='paid')=1 FROM merchant_payable WHERE merchant_id=1`, payable, held, principal, fees).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected payable %s held %s principal vouchers %d fee vouchers %d: %v", payable, held, principal, fees, err)
	}
}

func nileSettlementNode(t *testing.T, url, price string) *chainassets.Service {
	t.Helper()
	return nileSettlementPrices(t, url, price, "")
}

func nileSettlementPrices(t *testing.T, url, price, tokenPrice string) *chainassets.Service {
	t.Helper()
	now := time.Now().Unix()
	endpoint := chainassets.Endpoint{Network: chainassets.TRONNile, URL: url}
	rates := []chainassets.DepositQuoteRate{{AssetID: chainassets.TRONNileTRX, USDPerCoin: price, EstimatedGas: "0"}}
	if tokenPrice != "" {
		endpoint.TestUSDTContract = chainassets.NileDepositUSDTContract
		rates = append(rates, chainassets.DepositQuoteRate{AssetID: chainassets.NileWithdrawalUSDT, USDPerCoin: tokenPrice, EstimatedGas: "0"})
	}
	chain, err := chainassets.New(chainassets.Config{Timeout: 25 * time.Second, Networks: []chainassets.Endpoint{endpoint}, DepositQuotes: &chainassets.DepositQuoteConfig{
		Version: "nile-settlement-test", AsOf: now - 10, ValidUntil: now + 600, Assets: rates}}, wdTestLimiter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chain.Close() })
	return chain
}

// This test uses fixed project wallets. An exclusive txID file prevents
// accidentally running a second transfer with the same test configuration.
func TestMerchantNileTRXSettlementLive(t *testing.T) {
	runNileSettlementLive(t, os.Getenv("DEXWALLET_TEST_NILE_SETTLEMENT_TXID_FILE"), chainassets.TRONNileTRX)
}

func TestMerchantNileUSDTSettlementLive(t *testing.T) {
	runNileSettlementLive(t, os.Getenv("DEXWALLET_TEST_NILE_USDT_SETTLEMENT_TXID_FILE"), chainassets.NileWithdrawalUSDT)
}

func runNileSettlementLive(t *testing.T, marker, asset string) {
	t.Helper()
	token := asset == chainassets.NileWithdrawalUSDT
	if marker == "" {
		t.Skip("explicit Nile test transfer only")
	}
	name, price, tokenPrice := "nile_m_live", "10", ""
	budget, net, atoms := int64(267000), int64(733000), int64(0)
	if token {
		name, price, tokenPrice = "nile_usdt_m_live", "0.3", "1000"
		budget, net, atoms = 3345000, 0, 8996
	}
	ctx, db, ledger, s, _ := settlementTreasuryFixture(t, name, true, nileWithdrawalSender, asset)
	seedSettlementPayable(t, ctx, db, ledger, s, asset, nileWithdrawalRecipient)
	chain := nileSettlementPrices(t, "https://nile.trongrid.io", price, tokenPrice)
	id, q, r := submitSettlement(t, ctx, s, chain, bo.SettlementConsent{FeePolicy: bo.SettlementPolicy(asset)})
	if r.AssetId != asset || r.Sender != nileWithdrawalSender || r.Recipient != nileWithdrawalRecipient || r.NetSun != net || r.FeeCapSun != budget || r.ActivationFeeSun != 0 || r.UsdPerTrx != price ||
		r.NetTokenAtoms != atoms || r.UsdPerToken != tokenPrice || token && r.EnergyLimitSun != 3000000 {
		t.Fatal("unexpected Nile test terms", r)
	}
	raw, err := os.ReadFile(os.Getenv("DEXWALLET_TEST_NILE_SETTLEMENT_KEY_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	var encoded string
	if json.Unmarshal(raw, &encoded) != nil {
		t.Fatal("expected dedicated JSON key file")
	}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(encoded, "0x"))
	if err != nil {
		t.Fatal("invalid test signing key")
	}
	defer key.D.SetInt64(0)
	r, err = s.NileSettlements().Sign(ctx, chain, id, q, "", key, budget)
	if err != nil {
		t.Fatal("sign", err)
	}
	hash := r.PayoutSignature
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal("new txID file required before broadcast", err)
	}
	_, err = f.WriteString(hash + "\n")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	t.Logf("signed settlement=%s txID=%s net_sun=%d token_atoms=%d budget_sun=%d estimate_sun=%d energy_sun=%d", id, hash, r.NetSun, r.NetTokenAtoms, r.FeeCapSun, r.EstimatedFeeSun, r.EstimatedEnergySun)
	exec, err := bo.NewNileSettlements(db, strings.Repeat("i", 32))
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
			t.Fatal("solidification pending", hash, err)
		case <-time.After(4 * time.Second):
		}
	}
	if r.State != bo.SettlementSettled || r.PayoutSignature != hash {
		t.Fatal(r)
	}
	debit := decimal.New(net+min(r.NetworkFeeSun, budget), -6).Mul(decimal.RequireFromString(price))
	if token {
		debit = debit.Add(decimal.New(atoms, -6).Mul(decimal.RequireFromString(tokenPrice)))
		var logIndex int64
		if err = db.QueryRow("SELECT transfer_log_index FROM tron_payout WHERE tx_id=? AND token_contract=? AND token_atoms=? AND fee_limit_sun=3000000", hash, chainassets.NileDepositUSDTContract, atoms).Scan(&logIndex); err != nil || logIndex < 0 {
			t.Fatal("transfer event", err)
		}
		t.Logf("verified USDT Transfer log index %d", logIndex)
	}
	debit = debit.Truncate(2)
	if !debit.Equal(r.ChargedUsd) {
		t.Fatal("wrong debit", r.ChargedUsd, debit)
	}
	if again, e := exec.Advance(ctx, chain, id, hash, false); e != nil || again.PayoutSignature != hash || again.State != bo.SettlementSettled {
		t.Fatal("replay", e)
	}
	nileMerchantBalances(t, db, decimal.RequireFromString("12.50").Sub(debit).StringFixed(2), "0", 1, 0)
	var attempts int
	if err = db.QueryRow("SELECT attempts FROM tron_payout WHERE tx_id=?", hash).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatal("broadcast count", attempts, err)
	}
	t.Logf("solidified=%s actual_sun=%d charged_usd=%s released_usd=%s", hash, r.NetworkFeeSun, r.ChargedUsd, decimal.NewFromInt(10).Sub(debit))
}
