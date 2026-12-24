package backoffice

import (
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

func TestBaseSurplusCumulativeFeeCeiling(t *testing.T) {
	// Of the original 100 wei, a previous ordinary failure already cost 7.
	// The wallet approved up to 17 in total and a net refund of 83.
	a := model.ChainBaseSurplusAttempt{GrossAtoms: "93", PriorAtoms: "7", BudgetWei: "10"}
	for _, tc := range []struct {
		name, fault, actual, sent, pending, charged string
	}{
		{"fee rose after signing", SurplusPayer, "19", "83", "0", "17"},
		{"unused budget remains owed", SurplusPayer, "6", "83", "4", "13"},
		{"another ordinary failure", SurplusPayer, "19", "0", "83", "17"},
		{"platform caused this failure", SurplusPlatform, "19", "0", "93", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending, charged, err := baseSurplusBalance(chainassets.BaseSepoliaETH, a, tc.fault, tc.actual, tc.sent)
			if err != nil || pending != tc.pending || charged != tc.charged {
				t.Fatalf("pending %s, charged %s, err %v", pending, charged, err)
			}
		})
	}
}

func TestUSDCSurplusRetryUsesOnlyRemainingAtoms(t *testing.T) {
	// 0.000001 ETH at 2400/0.98 costs 2448 USDC atoms after truncation.
	first := model.ChainBaseSurplusAttempt{GrossAtoms: "10000", PriorAtoms: "0", BudgetWei: "1000000000000", EthUsd: "2400", UsdcUsd: "0.98"}
	remaining, charged, err := baseSurplusBalance(baseusdc.AssetID, first, SurplusPayer, "1100000000000", "0")
	if err != nil || remaining != "7552" || charged != "2448" {
		t.Fatal(remaining, charged, err)
	}

	// The new rate applies to the next signed budget only. Keep the original
	// cumulative ceiling by authorizing at most another 2552 USDC atoms.
	q := BaseSurplus{Asset: baseusdc.AssetID, Wallet: "payer", Sponsor: "sponsor", Responsibility: SurplusPayer,
		ExcessAtoms: "10000", PendingAtoms: remaining, ChargedAtoms: charged, ETHUSD: "2552", USDCUSD: "1", BudgetWei: "1000000000000"}
	if err = q.terms(); err != nil || q.TotalCapAtoms != "5000" || q.NetAtoms != "5000" {
		t.Fatal(q, err)
	}
	q.PendingAtoms = "2552"
	q.ExcessAtoms = "5000"
	if q.terms() == nil {
		t.Fatal("zero net USDC refund authorized")
	}
}
