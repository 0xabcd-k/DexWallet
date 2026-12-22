package backoffice

import (
	"encoding/json"
	"testing"

	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestNileTRXSettlementPreview(t *testing.T) {
	r := domain.SolSettlement{State: domain.SettlementQuoted, AssetId: chainassets.TRONNileTRX, Network: chainassets.TRONNile,
		AmountUsd: decimal.NewFromInt(10), NetSun: 733000, UsdPerTrx: "10", FeeCapSun: 267000}
	preview := func() map[string]any {
		t.Helper()
		data, err := settlementData(&domain.Service{}, r)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err = json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
		return fields
	}
	got := preview()
	if got["usdPerTrx"] != "10" || got["netTrx"] != "0.733" || got["feeCapTrx"] != "0.267" || got["estimatedFeeTrx"] != "0" || got["networkFeeTrx"] != "0" || got["feePolicy"] != "" || got["netEth"] != "" || got["netSol"] != "" {
		t.Fatal("free bandwidth", got)
	}
	if _, ok := got["firstReceiptFeeTrx"]; ok {
		t.Fatal("spurious activation hint")
	}
	r.UsdPerTrx, r.NetSun, r.FeeCapSun = "5", 900000, 1100000
	r.EstimatedFeeSun, r.FirstReceiptFeeSun = 1100000, 1100000
	got = preview()
	if got["firstReceiptFeeTrx"] != "1.1" || got["estimatedFeeTrx"] != "1.1" || got["feeCapTrx"] != "1.1" || got["netTrx"] != "0.9" {
		t.Fatal("activation", got)
	}
}

func TestNileUSDTSettlementPreview(t *testing.T) {
	r := domain.SolSettlement{State: domain.SettlementQuoted, AssetId: chainassets.NileWithdrawalUSDT, Network: chainassets.TRONNile,
		AmountUsd: decimal.NewFromInt(10), NetTokenAtoms: 9180102, UsdPerToken: "0.98", UsdPerTrx: "0.3", FeeCapSun: 3345000, EnergyLimitSun: 3000000,
		EstimatedEnergySun: 2965000, EstimatedFeeSun: 2965000, FirstReceiptFeeSun: 1500000}
	v, err := settlementData(&domain.Service{}, r)
	if err != nil || v.NetTestUsdt != "9.180102" || v.UsdPerTestUsdt != "0.98" || v.UsdPerTrx != "0.3" || v.NetTrx != "" || v.NetSol != "" || v.FundingCapSol != "" ||
		v.FeeCapTrx != "3.345" || v.EnergyLimitTrx != "3" || v.EstimatedEnergyTrx != "2.965" || v.EstimatedBandwidthTrx != "0" || v.FirstReceiptFeeTrx != "1.5" || v.FeePolicy != "" {
		t.Fatal("wrong preview", v, err)
	}
	r.EstimatedEnergySun, r.EstimatedFeeSun, r.FirstReceiptFeeSun = 1465000, 1810000, 0
	v, err = settlementData(&domain.Service{}, r)
	if err != nil || v.EstimatedBandwidthTrx != "0.345" || v.FirstReceiptFeeTrx != "" || v.EstimatedFeeTrx != "1.81" {
		t.Fatal("no extra Energy cost", v, err)
	}
}
