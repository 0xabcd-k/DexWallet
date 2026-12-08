//go:build integration

package chainassets

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/time/rate"
)

func TestLiveMerchantTONPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_MERCHANT_PREVIEW") != "1" {
		t.Skip("explicit TON Testnet emulation required")
	}
	api := os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
	if api == "" {
		api = "https://testnet.tonapi.io"
	}
	start := time.Now()
	qc := DepositQuoteConfig{Version: "test-ton-merchant", AsOf: start.Unix() - 1, ValidUntil: start.Unix() + 180,
		Assets: []DepositQuoteRate{{TONTestnetNative, "2", "0.001"}}, TONNative: &TONDepositFeeConfig{tonDepositPlatform, api}}
	s, err := New(Config{Timeout: 30 * time.Second, Networks: []Endpoint{{Network: TONTestnet, URL: api}}, DepositQuotes: &qc}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.publicTonAPI.SetLimit(rate.Every(1500 * time.Millisecond))
	q, err := s.PreviewMerchantTON(context.Background(), 1, "merchant-test-01", decimal.RequireFromString("0.02"), tonDepositUser, start.Add(time.Minute), true)
	if err != nil {
		t.Fatal(err)
	}
	total, budget := decimal.RequireFromString(q.TotalTON), decimal.RequireFromString(q.GasBudgetTON)
	simulated := decimal.RequireFromString(q.SimulatedGasTON)
	if q.OrderIdx != "merchant-test-01" || q.AmountUSD != "0.02" || q.PrincipalTON != "0.01" || !total.Equal(budget.Add(decimal.RequireFromString("0.01"))) ||
		!simulated.IsPositive() || simulated.GreaterThan(budget) || q.FailureBudgetUSD != budget.Mul(decimal.NewFromInt(2)).Truncate(2).StringFixed(2) || q.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatal("unexpected merchant preview", q)
	}
	if !decimal.RequireFromString(q.ChangeBudgetTON).IsPositive() {
		t.Fatal("missing independent change budget", q)
	}
	t.Logf("change budget=%s TON / %s USD", q.ChangeBudgetTON, q.ChangeBudgetUSD)
	t.Logf("order=%s principal=%s TON simulated gas=%s TON fee budget=%s TON total=%s TON failure budget=%s USD expires=%s", q.OrderIdx, q.PrincipalTON, q.SimulatedGasTON, q.GasBudgetTON, q.TotalTON, q.FailureBudgetUSD, time.UnixMilli(q.ExpiresAt).UTC().Format(time.RFC3339))
}

func TestLiveMerchantTONUSDTPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_TON_MERCHANT_USDT_PREVIEW") != "1" {
		t.Skip("explicit TON USDT Testnet emulation required")
	}
	api := os.Getenv("DEXWALLET_TEST_TON_EMULATOR")
	if api == "" {
		api = "https://testnet.tonapi.io"
	}
	start := time.Now()
	qc := DepositQuoteConfig{Version: "test-merchant-usdt", AsOf: start.Unix() - 1, ValidUntil: start.Unix() + 180,
		Assets: []DepositQuoteRate{{TONTestnetNative, "2", "0.001"}, {TONDepositTestUSDT, "0.98", "0.001"}}, TONTestUSDT: &TONDepositFeeConfig{tonDepositPlatform, api}}
	s, err := New(Config{Timeout: 30 * time.Second, Networks: []Endpoint{{Network: TONTestnet, URL: api, TestUSDTContract: TONDepositTestMaster}}, DepositQuotes: &qc}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.PreviewMerchantTONUSDT(context.Background(), 1, "merchant-usdt-test-01", decimal.RequireFromString("0.02"), tonDepositUser, start.Add(time.Minute), true)
	if err != nil {
		t.Fatal(err)
	}
	budget := decimal.RequireFromString(q.GasBudgetTON)
	simulated := decimal.RequireFromString(q.SimulatedGasTON)
	_, fee := merchantCoinAmounts(decimal.Zero, budget.Sub(decimal.RequireFromString(q.WalletPaidTON)).Mul(decimal.NewFromInt(2)), decimal.RequireFromString("0.98"), 6)
	if q.PrincipalUSDT != "0.020409" || !simulated.IsPositive() || simulated.GreaterThan(budget) || fee.String() != q.FeeBudgetUSDT || !fee.Add(decimal.RequireFromString(q.PrincipalUSDT)).Equal(decimal.RequireFromString(q.TotalUSDT)) {
		t.Fatal(q)
	}
	t.Logf("TON test USDT merchant preview: %+v", q)
	network := decimal.RequireFromString(q.ChangeNetworkTON)
	if !network.IsPositive() || !network.Mul(decimal.NewFromInt(2)).Equal(decimal.RequireFromString(q.ChangeNetworkUSD)) || decimal.RequireFromString(q.ChangeReserveTON).IsNegative() {
		t.Fatalf("unexpected reverse transfer estimate: %+v", q)
	}
}
