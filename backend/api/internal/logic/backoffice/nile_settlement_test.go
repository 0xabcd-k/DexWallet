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
