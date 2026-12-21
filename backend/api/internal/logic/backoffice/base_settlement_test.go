package backoffice

import (
	"encoding/json"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestBaseUSDCSettlementPreview(t *testing.T) {
	r := domain.SolSettlement{
		State: domain.SettlementQuoted, AssetId: baseusdc.AssetID, Network: chainassets.BaseSepolia,
		AmountUsd: decimal.NewFromInt(10), NetTokenAtoms: 10126530, UsdPerToken: "0.98", UsdPerEth: "2000",
		FeeCapWei: decimal.NewFromInt(38000000000000), FirstReceiptFeeWei: decimal.NewFromInt(8500000000000),
	}
	preview := func() map[string]any {
		t.Helper()
		data, err := settlementData(&domain.Service{}, r)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err = json.Unmarshal(wire, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	got := preview()
	if got["netUsdc"] != "10.12653" || got["usdPerUsdc"] != "0.98" || got["usdPerEth"] != "2000" ||
		got["feeCapEth"] != "0.000038" || got["firstReceiptFeeEth"] != "0.0000085" ||
		got["netEth"] != "" || got["fundingCapSol"] != "" || got["feePolicy"] != "" {
		t.Fatal("read-only USDC terms", got)
	}
	r.FirstReceiptFeeWei = decimal.Zero
	if _, found := preview()["firstReceiptFeeEth"]; found {
		t.Fatal("no premium should omit the first-receipt hint")
	}
}
