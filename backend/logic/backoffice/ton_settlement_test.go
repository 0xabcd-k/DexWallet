package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"
)

func TestTONSettlementRetryBudget(t *testing.T) {
	r := SolSettlement{AmountUsd: decimal.NewFromInt(10), SentNano: 9000000, FeeCapNano: 1000000}
	rate := decimal.NewFromInt(1000)
	fee, debit, err := tonSettlementCharge(r, settlementPrices{ton: rate}, false, 129999)
	if err != nil || fee != 129999 || debit.StringFixed(2) != "0.12" {
		t.Fatal(fee, debit, err)
	}
	r.UsedFeeNano, r.ChargedUsd = fee, debit
	for _, tc := range []struct {
		cost, want int64
		total      string
	}{
		{387735, 387735, "9.51"}, // The fraction left over from the failure contributes to the total.
		{900000, 870001, "10.00"},
	} {
		fee, debit, err = tonSettlementCharge(r, settlementPrices{ton: rate}, true, tc.cost)
		if err != nil || fee != tc.want || debit.Add(r.ChargedUsd).StringFixed(2) != tc.total {
			t.Fatal(tc, fee, debit, err)
		}
	}
}

func TestTONUSDTSettlementRetryBudget(t *testing.T) {
	r := SolSettlement{AssetId: chainassets.TONDepositTestUSDT, AmountUsd: decimal.NewFromInt(10), NetTokenAtoms: 9000, FeeCapNano: 5000000}
	prices := settlementPrices{ton: decimal.NewFromInt(200), token: decimal.NewFromInt(1000)}
	used, charged, err := tonSettlementCharge(r, prices, false, 374201)
	if err != nil || used != 374201 || charged.StringFixed(2) != "0.07" {
		t.Fatal(used, charged, err)
	}
	r.UsedFeeNano, r.ChargedUsd = used, charged
	for _, tc := range []struct {
		cost, want int64
		total      string
	}{
		{3746374, 3746374, "9.82"}, // Accumulate the fraction from the failed attempt.
		{5000000, 4625799, "10.00"},
	} {
		fee, debit, err := tonSettlementCharge(r, prices, true, tc.cost)
		if err != nil || fee != tc.want || debit.Add(charged).StringFixed(2) != tc.total {
			t.Fatal(tc, fee, debit, err)
		}
	}
}
