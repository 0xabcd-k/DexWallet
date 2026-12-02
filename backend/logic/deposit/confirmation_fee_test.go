package deposit

import (
	"context"
	"testing"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

func TestUnfundedSponsoredDepositIsIndicative(t *testing.T) {
	s := &Confirmations{}
	for _, q := range []chainassets.DepositPreview{
		{SolOrderIdx: "sol", SolMessage: "message"}, {BaseValidBefore: 123},
		{TRONReference: &tronnative.Head{}}, {TON: &chainassets.TONDepositTerms{}},
	} {
		q.WalletFeePreview, q.WalletAddress, q.Recipient, q.FeePayer = true, "wallet", "recipient", "sponsor"
		q.QuoteIdx, q.EstimatedGas, q.PayQuantity, q.MaxGas = "internal", "0.0012", "0.6", "0.0012"
		for _, b := range []*chainassets.DepositBeneficiary{nil, {UserID: 2, Idx: "beneficiary"}} {
			q.Beneficiary = b
			p, err := s.Offer(context.Background(), 1, q)
			if err != nil || !p.FeeFundingPending || p.QuoteIdx != "" || p.MaxGas != "" || p.HasUnfundedSponsoredFees() || p.SolMessage != "" || p.EstimatedGas != q.EstimatedGas || p.PayQuantity != q.PayQuantity || p.Beneficiary != b {
				t.Fatal("unfunded deposit exposed signable terms or lost pricing", p, err)
			}
		}
	}
}
