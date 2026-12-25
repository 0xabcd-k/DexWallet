package backoffice

import (
	"slices"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/shopspring/decimal"
)

func TestTreasuryRefundCoverage(t *testing.T) {
	const sender = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	const eth = chainassets.BaseSepoliaETH
	n := chainassets.Network{ID: chainassets.BaseSepolia, Family: chainassets.Base, Assets: []chainassets.Asset{{ID: eth, Decimals: 18}}}
	treasury, err := n.NormalizeOwner(sender)
	if err != nil {
		t.Fatal(err)
	}
	wallet := TreasuryWallet{Address: treasury, Roles: []string{WalletWithdrawal, WalletSettlement}, Balances: []chainassets.Balance{{AssetID: eth, Quantity: "1.999999999999999999", Status: chainassets.StatusOK}}}
	amount := decimal.New(1, 18)
	receipt := receiptFacts{ReceiptUnit: ReceiptUnit{Network: n.ID, AssetID: eth, Decimals: 18}, Received: amount.Mul(decimal.NewFromInt(3)), Matched: true, RequestID: 9,
		Expected: amount, RequestOK: true, Excess: amount.Add(amount), Remaining: amount.Add(amount), ReturnCount: 1, ReturnAsset: eth,
		Sent: amount, PayoutID: 15, PayoutOK: true, Recovery: chainsend.RecoveryReady, Outstanding: true}
	p := treasuryPayout{ID: 15, AssetID: eth, Sender: sender, State: chainsend.Prepared, Atoms: amount}
	for _, tc := range []struct {
		name, issue string
		change      func(*treasuryPayout, *receiptFacts)
	}{
		{"overlap", "", func(*treasuryPayout, *receiptFacts) {}},
		{"broadcast", TreasuryUnresolved, func(p *treasuryPayout, _ *receiptFacts) { p.State = chainsend.Submitted }},
		{"activity", TreasuryChanged, func(p *treasuryPayout, _ *receiptFacts) { p.Changed = true }},
		{"recipient", TreasuryConflict, func(_ *treasuryPayout, r *receiptFacts) { r.PayoutOK = false }},
		{"other sender", TreasuryOutside, func(p *treasuryPayout, _ *receiptFacts) { p.Sender = "0x1111111111111111111111111111111111111111" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTreasuryBook(n)
			b.addWallet(wallet)
			x, r := p, receipt
			tc.change(&x, &r)
			b.addPayout(x)
			b.addReceipt(r)
			a := b.totals()[0]
			if a.Pending.String() != "2" || a.Reserved.String() != "1" || a.PendingCount != 1 {
				t.Fatal("exposure", a)
			}
			if tc.issue == "" {
				if a.Headroom != "-0.000000000000000001" || a.RefundOverlap.String() != "1" || !slices.Contains(a.Issues, TreasuryDeficit) {
					t.Fatal("incorrect overlap or precision", a)
				}
			} else if a.Headroom != "" || !slices.Contains(a.Issues, tc.issue) {
				t.Fatal("unsafe estimate", a)
			}
		})
	}
}
