package backoffice

import (
	"testing"

	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

func TestBaseSurplusCumulativeFeeCeiling(t *testing.T) {
	// Of the original 100 wei, a previous ordinary failure already cost 7.
	// The wallet approved up to 17 in total and a net refund of 83.
	a := model.ChainBaseSurplusAttempt{GrossWei: "93", PriorWei: "7", BudgetWei: "10"}
	for _, tc := range []struct {
		name, fault, actual, sent, pending, charged string
	}{
		{"fee rose after signing", SurplusPayer, "19", "83", "0", "17"},
		{"unused budget remains owed", SurplusPayer, "6", "83", "4", "13"},
		{"another ordinary failure", SurplusPayer, "19", "0", "83", "17"},
		{"platform caused this failure", SurplusPlatform, "19", "0", "93", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending, charged, err := baseSurplusBalance(a, tc.fault, tc.actual, tc.sent)
			if err != nil || pending != tc.pending || charged != tc.charged {
				t.Fatalf("pending %s, charged %s, err %v", pending, charged, err)
			}
		})
	}
}
