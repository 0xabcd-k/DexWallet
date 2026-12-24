package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

func TestTONUSDTSurplusLiability(t *testing.T) {
	// The 10,000,000 nanoton limit at $2.50/TON is 25,000 micro USDT.
	// Rounding the two fee components individually would lose one atom here.
	for _, tc := range []struct {
		name, fault                                      string
		reserve, network, actual, sent, pending, charged int64
	}{
		{"combined rounding", SurplusPayer, 200, 1100, 200, 25000, 24997, 3},
		{"unexpected funding", SurplusPayer, 0, 1200, 6000, 25000, 24997, 3},
		{"single cap", SurplusPayer, 5000, 9999900, 9000, 25000, 0, 25000},
		{"failed before transfer", SurplusPayer, 5000, 1200, 6000, 0, 49997, 3},
		{"platform mistake", SurplusPlatform, 5000, 5000000, 5000, 50000, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := model.ChainTonSurplusAttempt{GrossAtoms: 50000, TonUsd: "2.5", UsdtUsd: "1", BudgetNano: 10000000, EstimatedFundingNano: tc.reserve}
			pending, charged, err := tonSurplusBalance(chainassets.TONDepositTestUSDT, a, tc.fault, tc.network, tc.actual, tc.sent)
			if err != nil || pending != tc.pending || charged != tc.charged {
				t.Fatalf("pending %d, charged %d, error %v", pending, charged, err)
			}
		})
	}
}
