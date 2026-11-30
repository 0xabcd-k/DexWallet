//go:build integration

package chainassets

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/ethereum/go-ethereum/common"
	"github.com/shopspring/decimal"
)

func TestLiveBaseETHWithdrawalPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_ETH_WITHDRAWAL_PREVIEW") != "1" {
		t.Skip("explicit read-only Base Sepolia validation")
	}
	rpc := os.Getenv("DEXWALLET_TEST_BASE_ETH_WITHDRAWAL_RPC")
	if rpc == "" {
		rpc = "https://sepolia.base.org"
	}
	now := time.Now().Unix()
	c := Config{Timeout: 25 * time.Second, Networks: []Endpoint{{Network: BaseSepolia, URL: rpc}}, DepositQuotes: &DepositQuoteConfig{Version: "withdrawal-base-readonly", AsOf: now - 10, ValidUntil: now + 120, Assets: []DepositQuoteRate{{AssetID: BaseSepoliaETH, USDPerCoin: "10000", EstimatedGas: "0"}}}}
	s, err := New(c, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.QuoteBaseETHWithdrawal(context.Background(), 1, depositFeePayer, "0xecd14f7586f5053cecae148ae26309c2277d86a8", decimal.NewFromInt(5))
	if err != nil {
		t.Fatal(err)
	}
	if !q.NetWei.Add(q.FeeBudgetWei).Equal(decimal.NewFromInt(500000000000000)) || q.FeeBudgetWei.LessThan(q.EstimatedFeeWei) || !q.ExpiresAt.After(time.Now()) {
		t.Fatal("invalid Base Sepolia preview")
	}
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(raw))
}

// The second address is a read-only control. No private key or broadcast is used.
func TestLiveBaseUSDCWithdrawalPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_BASE_USDC_WITHDRAWAL_PREVIEW") != "1" {
		t.Skip("explicit read-only Base Sepolia validation")
	}
	rpc := os.Getenv("DEXWALLET_TEST_BASE_ETH_WITHDRAWAL_RPC")
	if rpc == "" {
		rpc = "https://sepolia.base.org"
	}
	now := time.Now().Unix()
	c := Config{Timeout: 30 * time.Second, Networks: []Endpoint{{Network: BaseSepolia, URL: rpc}}, DepositQuotes: &DepositQuoteConfig{
		Version: "withdrawal-base-usdc-readonly", AsOf: now - 1, ValidUntil: now + 120,
		Assets: []DepositQuoteRate{{AssetID: BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}},
	}}
	s, err := New(c, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	prices, err := s.depositPrices(ctx, baseusdc.AssetID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	node, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[baseusdc.AssetID].network)
	if err != nil {
		t.Fatal(err)
	}
	type observation struct {
		Quote                 BaseUSDCWithdrawalQuote
		RecipientBalanceAtoms string
		ComparisonGas         uint64
	}
	var observations []observation
	from := strings.ToLower(depositFeePayer)
	if wallet := os.Getenv("DEXWALLET_TEST_BASE_USDC_WITHDRAWAL_PREVIEW_SENDER"); wallet != "" {
		from = strings.ToLower(wallet)
	}
	treasury, err := node.usdcBalance(from)
	if err != nil {
		t.Fatal(err)
	}
	const comparisonAtoms = 1000
	for _, recipient := range []string{"0xecd14f7586f5053cecae148ae26309c2277d86a8", "0xecd14f7586f5053cecae148ae26309c2277d86a9"} {
		balance, err := node.usdcBalance(recipient)
		if err != nil {
			t.Fatal(err)
		}
		tx, _, err := node.withdrawalEnvelope(from, baseusdc.SepoliaContract)
		if err != nil {
			t.Fatal(err)
		}
		tx.Value = new(big.Int)
		tx.Data = baseusdc.TransferData(common.HexToAddress(recipient), big.NewInt(comparisonAtoms))
		compare, err := node.estimateWithdrawalGas(from, tx)
		if err != nil {
			t.Fatal(err)
		}
		q, err := node.quoteUSDCWithdrawal(from, recipient, decimal.RequireFromString("0.05"), prices, nil)
		if err != nil {
			t.Fatal(err)
		}
		atCap := q.NetAtoms.Shift(-6).Mul(q.USDPerUSDC).Add(q.FeeBudgetWei.Shift(-18).Mul(q.USDPerETH))
		if q.FirstReceiptFeeWei.IsPositive() != (balance.Sign() == 0) || !q.NetAtoms.IsPositive() || q.FeeBudgetWei.LessThan(q.EstimatedFeeWei) || atCap.GreaterThan(q.TotalUSD) || q.TotalUSD.Sub(atCap).GreaterThanOrEqual(q.USDPerUSDC.Shift(-6)) {
			t.Fatal("invalid token amount or fee budget", q)
		}
		observations = append(observations, observation{q, balance.String(), compare})
	}
	if observations[0].RecipientBalanceAtoms == "0" || observations[1].RecipientBalanceAtoms != "0" {
		t.Fatal("recipient control balances changed", observations)
	}
	encoded, err := json.Marshal(struct {
		TreasuryBalanceAtoms string
		ComparisonAtoms      int
		Observations         []observation
	}{treasury.String(), comparisonAtoms, observations})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(encoded))
}
