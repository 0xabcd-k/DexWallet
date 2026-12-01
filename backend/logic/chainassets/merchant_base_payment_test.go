package chainassets

import (
	"math/big"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
)

// Both funding and the refund are expressed in the contract's indivisible USDC units.
func TestMerchantBaseFeeSettlement(t *testing.T) {
	q := DepositPreview{MerchantOrderIdx: "04677764173951804", AssetID: baseusdc.AssetID, GasAssetID: BaseSepoliaETH, TargetUSD: "0.01", NetUSD: "0.01", GasUSDPerCoin: "2000", USDPerCoin: "0.98", MaxGas: "0.000001140662324822", EstimatedGas: "0.000001140662324822", GasUSD: "0.002281324649644", PayQuantity: "0.012533"}
	m, err := q.MerchantBasePayment()
	if err != nil {
		t.Fatal(err)
	}
	if m.Principal.String() != "0.010205" || m.FeeCap.String() != "0.002328" {
		t.Fatal(m)
	}
	for _, tc := range []struct {
		wei             int64
		charged, change string
	}{
		{0, "0", "0.002328"}, {864249394174, "0.001763", "0.000565"},
		{1140662324822, "0.002327", "0.000001"}, {2140662324822, "0.002327", "0.000001"},
	} {
		fee, refund, _ := m.Settle(big.NewInt(tc.wei))
		if fee.String() != tc.charged || refund.String() != tc.change {
			t.Errorf("%d wei: fee=%s refund=%s", tc.wei, fee, refund)
		}
	}
	q.PayQuantity = "0.012532"
	if _, err = q.MerchantBasePayment(); err == nil {
		t.Fatal("accepted a different gross authorization")
	}
}
