package backoffice

import (
	"testing"

	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestTONSettlementAmounts(t *testing.T) {
	r := domain.SolSettlement{State: domain.SettlementQuoted, AssetId: chainassets.TONTestnetNative, Network: chainassets.TONTestnet,
		AmountUsd: decimal.NewFromInt(10), SentNano: 9000000, EstimatedGainNano: 8996108, FeeCapNano: 1000000, EstimatedFeeNano: 387735, UsdPerTon: "1000"}
	preview, err := settlementData(&domain.Service{}, r)
	if err != nil || preview.SentTon != "0.009" || preview.EstimatedGainTon != "0.008996108" || preview.RecipientFeeTon != "0.000003892" ||
		preview.EstimatedFeeTon != "0.000387735" || preview.FeeCapTon != "0.001" || preview.ActualGainTon != "" || preview.FeePolicy != "" || preview.NetSol != "" {
		t.Fatal(preview, err)
	}
	r.State, r.ActualGainNano, r.NetworkFeeNano, r.PlatformStorageNano = domain.SettlementSettled, 8996000, 387735, 85029
	result, err := settlementData(&domain.Service{}, r)
	if err != nil || result.ActualGainTon != "0.008996" || result.EstimatedGainTon != preview.EstimatedGainTon ||
		result.PlatformStorageTon != "0.000085029" || result.NetworkFeeTon != "0.000387735" {
		t.Fatal(result, err)
	}
}

func TestTONUSDTSettlementAmounts(t *testing.T) {
	r := domain.SolSettlement{State: domain.SettlementQuoted, AssetId: chainassets.TONDepositTestUSDT, Network: chainassets.TONTestnet,
		AmountUsd: decimal.NewFromInt(10), NetTokenAtoms: 9000, UsdPerToken: "1000", UsdPerTon: "200", FeeCapNano: 5000000, EstimatedFeeNano: 2769808, EstimatedFundingNano: 974433}
	preview, err := settlementData(&domain.Service{}, r)
	if err != nil || preview.UsdPerTestUsdt != "1000" || preview.UsdPerTon != "200" || preview.NetTestUsdt != "0.009" || preview.EstimatedFundingTon != "0.000974433" || preview.ActualFundingTon != "" || preview.SentTon != "" || preview.RecipientFeeTon != "" {
		t.Fatal(preview, err)
	}
	r.State = domain.SettlementSettled
	result, err := settlementData(&domain.Service{}, r)
	if err != nil || result.ActualFundingTon != "0" || result.ActualGainTon != "" || result.EstimatedFundingTon != preview.EstimatedFundingTon {
		t.Fatal(result, err)
	}
}
