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
