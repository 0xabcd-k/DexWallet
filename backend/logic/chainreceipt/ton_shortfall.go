package chainreceipt

import (
	"context"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// RecordTONCollection checks the signed dispatch all the way to the actual
// recipient event. Neither the Jetton reserve nor excess is a network cost.
func (s *Service) RecordTONCollection(ctx context.Context, e chainassets.TONEvidence, r chainassets.TONDepositRelay) (Receipt, int64, int64, error) {
	var receipt Receipt
	var total *big.Int
	var paid int64
	var err error
	if r.Jetton == nil {
		receipt, total, err = verifyTONDeposit(e, r, &paid)
	} else {
		var costs *TONJettonCosts
		receipt, total, costs, err = verifyTONJettonDeposit(e, r, &paid)
		if err == nil {
			paid += costs.SenderPaid
		}
	}
	if err != nil {
		return Receipt{}, 0, 0, err
	}
	if !total.IsInt64() || total.Sign() <= 0 || paid < 0 || paid > total.Int64()-receipt.PlatformStorageNano {
		return Receipt{}, 0, 0, ErrReceiveMismatch
	}
	_, err = s.record(ctx, receipt)
	return receipt, total.Int64(), paid, err
}
