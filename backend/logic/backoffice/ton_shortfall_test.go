package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestTONShortfallCharge(t *testing.T) {
	v := Shortfall{Responsibility: SurplusPayer, TON: &chainassets.TONShortfallPrice{GasNano: 5000000, WalletPaidNano: 1000000, TONUSD: "20"}}
	for _, tc := range []struct {
		name                 string
		total, storage, paid int64
		want                 string
	}{
		{"actual after wallet and platform storage", 4200000, 200000, 1000000, "0.06"},
		{"higher wallet payment", 5200000, 200000, 2000000, "0.06"},
		{"quoted USD cap when wallet paid less", 6200000, 100000, 0, "0.08"},
		{"less than one cent", 1499999, 0, 1000000, "0.00"},
		{"no wallet payment on skipped dispatch", 650000, 100, 0, "0.01"},
		{"wallet contribution exceeds fees", 400000, 50000, 400000, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fee, err := v.tonFee(tc.total, tc.storage, tc.paid)
			if tc.want == "" {
				if err == nil {
					t.Fatal("contradictory cost evidence")
				}
				return
			}
			if err != nil || fee.StringFixed(2) != tc.want {
				t.Fatal(fee, err)
			}
		})
	}
	v.Responsibility = SurplusPlatform
	if fee, err := v.tonFee(4200000, 200000, 1000000); err != nil || !fee.IsZero() {
		t.Fatal(fee, err)
	}
}
