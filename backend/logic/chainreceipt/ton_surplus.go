package chainreceipt

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type tonSurplusSource interface {
	ReadTONSurplusEvidence(context.Context, chainassets.TONSurplusLookup) (chainassets.TONEvidence, error)
}

// RecordSurplus observes the original signed return. Native transfers carry
// no Jetton fields. Both paths use the same proofs as standard withdrawals.
func (s *TONService) RecordSurplus(ctx context.Context, r TONJettonSentRequest, w TONWithdrawalWallet) (TONSentStored, TONJettonWithdrawalCost, error) {
	src, ok := s.verifier.source.(tonSurplusSource)
	if !ok {
		return TONSentStored{}, TONJettonWithdrawalCost{}, ErrUnsupported
	}
	if !chainassets.IsTONWithdrawalAsset(r.AssetID) || (r.AssetID == chainassets.TONTestnetNative && r.Master != "") || (r.AssetID == chainassets.TONDepositTestUSDT && r.Master != chainassets.TONDepositTestMaster) {
		return TONSentStored{}, TONJettonWithdrawalCost{}, ErrInvalidRequest
	}
	e, err := src.ReadTONSurplusEvidence(ctx, chainassets.TONSurplusLookup{
		Sender: r.Sender, Recipient: r.Recipient, AssetID: r.AssetID, BodyHash: r.BodyHash, ValidUntil: w.ValidUntil,
	})
	if err != nil {
		return TONSentStored{}, TONJettonWithdrawalCost{}, err
	}
	if r.AssetID == chainassets.TONDepositTestUSDT {
		return s.recordJettonWithdrawalProof(ctx, r, w, e)
	}
	stored, err := s.recordNativeProof(ctx, r.TONSentRequest, &w, e)
	return stored, TONJettonWithdrawalCost{}, err
}
