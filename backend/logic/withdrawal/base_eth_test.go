package withdrawal

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	"github.com/shopspring/decimal"
)

type capturedBaseWithdrawal struct {
	Request  chainreceipt.BaseRequest
	Evidence chainassets.BaseEvidence
}

func (c capturedBaseWithdrawal) Catalog() []chainassets.Network {
	return []chainassets.Network{{ID: chainassets.BaseSepolia, Family: chainassets.Base, Assets: []chainassets.Asset{{ID: chainassets.BaseSepoliaETH, Origin: chainassets.Native, Decimals: 18}, {ID: baseusdc.AssetID, Contract: baseusdc.SepoliaContract, Origin: chainassets.Issuer, Decimals: 6}}}}
}
func (c capturedBaseWithdrawal) ReadBaseEvidence(context.Context, string, string) (chainassets.BaseEvidence, error) {
	return c.Evidence, nil
}

func TestBaseETHRecordedPayoutCost(t *testing.T) {
	for _, tc := range []struct{ fixture, net, l2, l1, totalFee, usd, rate, budget, charged, returned string }{
		// The older 1,000 wei payout predates A05. Its sub-cent outcome is priced using illustrative terms.
		{"base-payout-eth", "1000", "126330000000", "163", "126330000163", "0.01", "2000", "4999999999000", "0.00", "0.01"},
		// Actual A05 order and its finalized network receipt.
		{"base-eth-withdrawal-sepolia", "499733939978406", "105275000000", "32640021594", "137915021594", "5.00", "10000", "266060021594", "4.99", "0.01"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			b, err := os.ReadFile("../chainreceipt/testdata/" + tc.fixture + ".json")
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
			if tx.ExecutionFeeAtoms != tc.l2 || tx.L1FeeAtoms != tc.l1 || tx.OperatorFeeAtoms != "0" || tx.FeeAtoms != tc.totalFee || r.Event.Atoms != tc.net {
				t.Fatal(tx, r.Event)
			}
			q := chainassets.BaseETHWithdrawalQuote{TotalUSD: decimal.RequireFromString(tc.usd), USDPerETH: decimal.RequireFromString(tc.rate), NetWei: decimal.RequireFromString(r.Event.Atoms), FeeBudgetWei: decimal.RequireFromString(tc.budget)}
			charged, err := BaseETHDebitUSD(q, decimal.RequireFromString(tx.FeeAtoms), Completed)
			if err != nil || charged.StringFixed(2) != tc.charged || q.TotalUSD.Sub(charged).StringFixed(2) != tc.returned {
				t.Fatal(charged, err)
			}
		})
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

func TestBaseUSDCRecordedPayoutCost(t *testing.T) {
	b, err := os.ReadFile("../chainreceipt/testdata/base-payout-usdc.json")
	if err != nil {
		t.Fatal(err)
	}
	var c capturedBaseWithdrawal
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	r, err := chainreceipt.NewBaseVerifier(c).Verify(context.Background(), c.Request)
	if err != nil {
		t.Fatal(err)
	}
	tx, ev := r.Transaction, r.Event
	if ev.Kind != chainreceipt.EVMLog || ev.AssetID != baseusdc.AssetID || ev.Atoms != "1000" || ev.RecipientOwner != c.Request.Recipient || tx.ExecutionFeeAtoms != "270282000000" || tx.L1FeeAtoms != "167" || tx.OperatorFeeAtoms != "0" || tx.FeeAtoms != "270282000167" {
		t.Fatal("unexpected receipt", r)
	}
	// Historical transfer with synthetic rates: each term is sub-cent; together they cross one cent.
	q := chainassets.BaseUSDCWithdrawalQuote{TotalUSD: decimal.RequireFromString("0.02"), NetAtoms: decimal.RequireFromString(ev.Atoms), USDPerUSDC: decimal.RequireFromString("0.98"), USDPerETH: decimal.NewFromInt(35000), FeeBudgetWei: decimal.NewFromInt(500000000000)}
	for _, tc := range []struct{ outcome, fee, debit, refund string }{
		{Completed, tx.FeeAtoms, "0.01", "0.01"}, {OrdinaryFailure, tx.FeeAtoms, "0.00", "0.02"},
		{OrdinaryFailure, "300000000000", "0.01", "0.01"}, {OrdinaryFailure, "1000000000000", "0.01", "0.01"},
		{Completed, "1000000000000", "0.01", "0.01"}, {PlatformFault, tx.FeeAtoms, "0.00", "0.02"},
	} {
		charged, err := BaseUSDCDebitUSD(q, decimal.RequireFromString(tc.fee), tc.outcome)
		if err != nil || charged.StringFixed(2) != tc.debit || q.TotalUSD.Sub(charged).StringFixed(2) != tc.refund {
			t.Fatal(tc, charged, err)
		}
	}
	if _, err := BaseUSDCDebitUSD(q, decimal.RequireFromString(tx.FeeAtoms), Executing); err == nil {
		t.Fatal("pending transfer treated as settled")
	}
}

func TestBaseUSDCFinalWithdrawalReceipt(t *testing.T) {
	b, err := os.ReadFile("../chainreceipt/testdata/base-usdc-withdrawal-sepolia.json")
	if err != nil {
		t.Fatal(err)
	}
	var c capturedBaseWithdrawal
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	r, err := chainreceipt.NewBaseVerifier(c).Verify(context.Background(), c.Request)
	if err != nil {
		t.Fatal(err)
	}
	if r.Event.Kind != chainreceipt.EVMLog || r.Event.Instruction != 1 || r.Event.Atoms != "49950" || r.Transaction.Slot != 65229619 || r.Transaction.FeeAtoms != "290888869415" {
		t.Fatal("unexpected finalized payout", r.Event, r.Transaction)
	}
	q := chainassets.BaseUSDCWithdrawalQuote{
		TotalUSD: decimal.RequireFromString("0.05"), USDPerUSDC: decimal.RequireFromString("0.98"), USDPerETH: decimal.NewFromInt(2000),
		NetAtoms: decimal.RequireFromString(r.Event.Atoms), FeeBudgetWei: decimal.NewFromInt(524152373977),
	}
	debit, err := BaseUSDCDebitUSD(q, decimal.RequireFromString(r.Transaction.FeeAtoms), Completed)
	if err != nil || debit.StringFixed(2) != "0.04" || q.TotalUSD.Sub(debit).StringFixed(2) != "0.01" {
		t.Fatal(debit, err)
	}
}
