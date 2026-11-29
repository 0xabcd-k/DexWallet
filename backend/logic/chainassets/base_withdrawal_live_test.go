//go:build integration

package chainassets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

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
