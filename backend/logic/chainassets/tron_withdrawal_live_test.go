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

func TestLiveNileTRXWithdrawalPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_NILE_TRX_WITHDRAWAL_PREVIEW") != "1" {
		t.Skip("explicit read-only Nile validation")
	}
	rpc := os.Getenv("DEXWALLET_CHAIN_TRON_NILE_RPC_URL")
	if rpc == "" {
		rpc = "https://nile.trongrid.io"
	}
	now := time.Now().Unix()
	c := Config{Timeout: 25 * time.Second, Networks: []Endpoint{{Network: TRONNile, URL: rpc}},
		DepositQuotes: &DepositQuoteConfig{Version: "nile-trx-readonly", AsOf: now - 1, ValidUntil: now + 120,
			Assets: []DepositQuoteRate{{AssetID: TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}}}
	s, err := New(c, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	total := decimal.NewFromInt(5)
	q, err := s.PreviewNileTRXWithdrawal(context.Background(), 1, nileResourceOwner, tronOwner, total)
	if err != nil {
		t.Fatal(err)
	}
	if !q.NetTRX.IsPositive() || q.EstimatedFeeTRX.GreaterThan(q.FeeBudgetTRX) || q.NetTRX.Add(q.FeeBudgetTRX).Mul(q.USDPerTRX).GreaterThan(total) ||
		!q.EstimatedDebitUSD.Equal(q.NetTRX.Add(q.EstimatedFeeTRX).Mul(q.USDPerTRX).Truncate(2)) || !q.ExpiresAt.After(time.Now()) {
		t.Fatalf("inconsistent preview %+v", q)
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))
}
