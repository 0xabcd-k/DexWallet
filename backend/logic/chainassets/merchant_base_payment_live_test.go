//go:build integration

package chainassets

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
)

// Only reads the testnet RPC and simulates calls. No test keys are required.
func TestLiveMerchantBaseGasQuotes(t *testing.T) {
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit read-only Base Sepolia RPC required")
	}
	const wallet = "0xecd14f7586f5053cecae148ae26309c2277d86a8"
	now := time.Now().Unix()
	route := &BaseDepositFeeConfig{FeePayer: depositFeePayer, Recipient: depositFeePayer}
	cfg := DepositQuoteConfig{Version: "merchant-base-gas-preview", AsOf: now - 10, ValidUntil: now + 300,
		BaseETH: route, BaseUSDC: route, BaseETHExecutionWindow: 5 * time.Minute, BaseUSDCExecutionWindow: 5 * time.Minute,
		Assets: []DepositQuoteRate{{AssetID: BaseSepoliaETH, USDPerCoin: "2000", EstimatedGas: "0"}, {AssetID: baseusdc.AssetID, USDPerCoin: "0.98", EstimatedGas: "0"}},
	}
	service, err := New(Config{Timeout: 25 * time.Second, Networks: []Endpoint{{Network: BaseSepolia, URL: rpc}}, DepositQuotes: &cfg}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, asset := range []string{BaseSepoliaETH, baseusdc.AssetID} {
		t.Run(asset, func(t *testing.T) {
			q, err := service.PreviewMerchantBase(context.Background(), 1, asset, "04677764173951804", "0.01", wallet, true)
			if err != nil {
				t.Fatal(err)
			}
			b, err := q.BaseGasBudgets()
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("block=%s main_limit_wei=%s change_estimate_eth=%s change_limit_wei=%s main_usd_cap=%s change_usd_cap=%s", q.FeeBlockHash, b.PaymentWei, q.BaseChangeGas.EstimateETH, b.ChangeWei, b.PaymentUSD.StringFixed(2), b.ChangeUSD.StringFixed(2))
		})
	}
}
