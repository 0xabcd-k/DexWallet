//go:build integration

package chainassets

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestLiveMerchantNileTRXPreview(t *testing.T) {
	if os.Getenv("DEXWALLET_TEST_NILE_TRX_MERCHANT_PREVIEW") != "1" {
		t.Skip("explicit read-only Nile merchant preview")
	}
	rpc := os.Getenv("DEXWALLET_CHAIN_TRON_NILE_RPC_URL")
	if rpc == "" {
		rpc = "https://nile.trongrid.io"
	}
	now := time.Now()
	cfg := Config{Timeout: 20 * time.Second, Networks: []Endpoint{{Network: TRONNile, URL: rpc}},
		DepositQuotes: &DepositQuoteConfig{Version: "nile-merchant-preview", AsOf: now.Unix() - 1, ValidUntil: now.Unix() + 120,
			TRONTRX: &TRONDepositFeeConfig{ResourceOwner: nileResourceOwner, Recipient: nileResourceOwner},
			Assets:  []DepositQuoteRate{{AssetID: TRONNileTRX, USDPerCoin: "0.30", EstimatedGas: "0"}}}}
	s, err := New(cfg, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.PreviewMerchantNileTRX(context.Background(), 7, tronOwner, decimal.RequireFromString("0.01"), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if q.PrincipalTRX.String() != "0.033334" || !q.PrincipalTRX.Add(q.EstimatedBurnTRX).Equal(q.EstimatedTotalTRX) ||
		q.EstimatedBurnTRX.GreaterThan(q.BurnWithoutBandwidthTRX) || !q.ExpiresAt.After(time.Now()) {
		t.Fatalf("unexpected merchant preview: %+v", q)
	}
	t.Logf("block=%d USD/TRX=%s principal=%s TRX estimated_burn=%s TRX full_burn_at_current_price=%s TRX estimated_total=%s TRX insufficient=%v expires=%s",
		q.ReferenceBlock, q.USDPerTRX, q.PrincipalTRX, q.EstimatedBurnTRX, q.BurnWithoutBandwidthTRX, q.EstimatedTotalTRX, q.InsufficientBalance, q.ExpiresAt.UTC().Format(time.RFC3339Nano))
}
