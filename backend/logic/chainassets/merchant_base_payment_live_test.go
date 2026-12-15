//go:build integration

package chainassets

import (
	"context"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
)

// Only reads the testnet RPC and simulates calls. No test keys are required.
const liveBaseMerchantWallet = "0xecd14f7586f5053cecae148ae26309c2277d86a8"

func liveBaseMerchantService(t *testing.T) *Service {
	t.Helper()
	rpc := os.Getenv("DEXWALLET_TEST_BASE_MERCHANT_QUOTE_RPC")
	if rpc == "" {
		t.Skip("explicit read-only Base Sepolia RPC required")
	}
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
	t.Cleanup(func() { service.Close() })
	return service
}

func TestLiveMerchantBaseGasQuotes(t *testing.T) {
	service := liveBaseMerchantService(t)
	for _, asset := range []string{BaseSepoliaETH, baseusdc.AssetID} {
		t.Run(asset, func(t *testing.T) {
			q, err := service.PreviewMerchantBase(context.Background(), 1, asset, "04677764173951804", "0.01", liveBaseMerchantWallet, true)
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

func TestLiveCombinedBaseETHPreview(t *testing.T) {
	service := liveBaseMerchantService(t)
	// A $0.02 order, with $0.01 covered by the balance.
	e, err := service.EstimateCombinedBase(context.Background(), 1, BaseSepoliaETH, "04677764173951804", "0.01", liveBaseMerchantWallet)
	if err != nil {
		t.Fatal(err)
	}
	q := e.Snapshot
	if q.QuoteIdx != "" || q.BaseValidBefore != 0 || q.TargetUSD != "0.01" || e.Payment.Principal.String() != "0.000005" || e.Payment.Principal.Add(e.Payment.FeeCap).String() != q.PayQuantity || q.FeeBlockHash == "" || q.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatal("unexpected Base ETH split pricing")
	}
	t.Logf("block=%s principal_eth=%s wallet_total_eth=%s main_cap_wei=%s change_estimate_eth=%s change_cap_wei=%s failure_cap_usd=%s change_cap_usd=%s insufficient_eth=%t", q.FeeBlockHash, e.Payment.Principal, q.PayQuantity, e.Budgets.PaymentWei, q.BaseChangeGas.EstimateETH, e.Budgets.ChangeWei, e.Budgets.PaymentUSD.StringFixed(2), e.Budgets.ChangeUSD.StringFixed(2), e.InsufficientAsset)
}

func TestLiveCombinedBaseUSDCPreview(t *testing.T) {
	service := liveBaseMerchantService(t)
	e, err := service.EstimateCombinedBase(context.Background(), 1, baseusdc.AssetID, "04677764173951804", "0.01", liveBaseMerchantWallet)
	if err != nil {
		t.Fatal(err)
	}
	q := e.Snapshot
	if q.QuoteIdx != "" || q.BaseValidBefore != 0 || q.AssetID != baseusdc.AssetID || q.TargetUSD != "0.01" ||
		e.Payment.Principal.String() != "0.010205" || e.Payment.Principal.Add(e.Payment.FeeCap).String() != q.PayQuantity ||
		q.FeeBlockHash == "" || q.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatal("unexpected Base USDC split pricing")
	}
	t.Logf("block=%s principal_usdc=%s fee_cap_usdc=%s wallet_total_usdc=%s main_cap_wei=%s change_estimate_eth=%s change_cap_wei=%s failure_cap_usd=%s change_cap_usd=%s insufficient_usdc=%t", q.FeeBlockHash, e.Payment.Principal, e.Payment.FeeCap, q.PayQuantity, e.Budgets.PaymentWei, q.BaseChangeGas.EstimateETH, e.Budgets.ChangeWei, e.Budgets.PaymentUSD.StringFixed(2), e.Budgets.ChangeUSD.StringFixed(2), e.InsufficientAsset)
}

func TestLiveCombinedBaseUSDCChangeGas(t *testing.T) {
	s := liveBaseMerchantService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	n, err := s.currentBaseFeeBlock(ctx, s.quotes.assets[baseusdc.AssetID].network)
	if err != nil {
		t.Fatal(err)
	}
	balance, err := n.usdcBalance(liveBaseMerchantWallet)
	if err != nil || balance.Sign() == 0 {
		t.Fatal("positive control balance required", err)
	}
	amount := big.NewInt(1541)
	normal, err := n.simulateChange(baseusdc.AssetID, depositFeePayer, liveBaseMerchantWallet, amount, false)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := n.simulateChange(baseusdc.AssetID, depositFeePayer, liveBaseMerchantWallet, amount, true)
	if err != nil {
		t.Fatal(err)
	}
	if empty.gasUsed <= normal.gasUsed || empty.budget().Cmp(normal.budget()) <= 0 {
		t.Fatal("expected higher cost when the payment empties the token balance")
	}
	t.Logf("block=%s amount_atoms=%s funded_gas=%d empty_gas=%d funded_cap_wei=%s empty_cap_wei=%s", n.block.Hash.Hex(), amount, normal.gasUsed, empty.gasUsed, normal.budget(), empty.budget())
}
