package backoffice

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestTONSettlementRetryBudget(t *testing.T) {
	r := SolSettlement{AmountUsd: decimal.NewFromInt(10), SentNano: 9000000, FeeCapNano: 1000000}
	rate := decimal.NewFromInt(1000)
	fee, debit, err := tonSettlementCharge(r, rate, false, 129999)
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
		fee, debit, err = tonSettlementCharge(r, rate, true, tc.cost)
		if err != nil || fee != tc.want || debit.Add(r.ChargedUsd).StringFixed(2) != tc.total {
			t.Fatal(tc, fee, debit, err)
		}
	}
}
