package withdrawal

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/shopspring/decimal"
)

type capturedBaseWithdrawal struct {
	Request  chainreceipt.BaseRequest
	Evidence chainassets.BaseEvidence
}

func (c capturedBaseWithdrawal) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.BaseSepolia, Family: chainassets.Base, Assets: []chainassets.Asset{{ID: chainassets.BaseSepoliaETH, Origin: chainassets.Native, Decimals: 18}}}}
}
func (c capturedBaseWithdrawal) ReadBaseEvidence(context.Context, string, string) (chainassets.BaseEvidence, error) {
	return c.Evidence, nil
}

func TestBaseETHRecordedPayoutCost(t *testing.T) {
	b, err := os.ReadFile("../chainreceipt/testdata/base-payout-eth.json")
	if err != nil {
		t.Fatal(err)
	}
	var c capturedBaseWithdrawal
	if err = json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	r, err := chainreceipt.NewBaseVerifier(c).Verify(context.Background(), c.Request)
	if err != nil {
		t.Fatal(err)
	}
	tx := r.Transaction
	if tx.ExecutionFeeAtoms != "126330000000" || tx.L1FeeAtoms != "163" || tx.OperatorFeeAtoms != "0" || tx.FeeAtoms != "126330000163" || r.Event.Atoms != "1000" {
		t.Fatal(tx, r.Event)
	}
	// The transfer predates A05. Apply an illustrative USD rate and a one-cent
	// budget to its observed amount and actual fee to exercise sub-cent settlement.
	q := chainassets.BaseETHWithdrawalQuote{TotalUSD: decimal.RequireFromString("0.01"), USDPerETH: decimal.NewFromInt(2000), NetWei: decimal.RequireFromString(r.Event.Atoms), FeeBudgetWei: decimal.NewFromInt(4999999999000)}
	charged, err := BaseETHDebitUSD(q, decimal.RequireFromString(tx.FeeAtoms), Completed)
	if err != nil || !charged.IsZero() {
		t.Fatal(charged, err)
	}
}

func TestBaseETHAuthorizedFeeAndRefund(t *testing.T) {
	q := chainassets.BaseETHWithdrawalQuote{TotalUSD: decimal.NewFromInt(5), USDPerETH: decimal.NewFromInt(10000), NetWei: decimal.NewFromInt(495000000000000), FeeBudgetWei: decimal.NewFromInt(5000000000000)}
	for _, tc := range []struct{ outcome, fee, charged, returned string }{
		{Completed, "2234567890123", "4.97", "0.03"}, {Completed, "7000000000000", "5.00", "0.00"},
		{OrdinaryFailure, "2234567890123", "0.02", "4.98"}, {OrdinaryFailure, "7000000000000", "0.05", "4.95"},
		{PlatformFault, "2234567890123", "0.00", "5.00"},
	} {
		got, err := BaseETHDebitUSD(q, decimal.RequireFromString(tc.fee), tc.outcome)
		if err != nil || got.StringFixed(2) != tc.charged || q.TotalUSD.Sub(got).StringFixed(2) != tc.returned {
			t.Fatal(tc, got, err)
		}
	}
	for _, tc := range []struct{ fee, outcome string }{{"-1", Completed}, {"0.1", Completed}, {"1", Executing}} {
		if _, err := BaseETHDebitUSD(q, decimal.RequireFromString(tc.fee), tc.outcome); err == nil {
			t.Fatal("unverified cost accepted", tc)
		}
	}
}
