package chainreceipt

import (
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Only the platform dispatch executed. These amounts describe the chain
// receipt, not a fee authorized against either user's USD balance.
type TONDepositDispatchNotSent struct {
	FeeNano, PlatformStorageNano int64
}

func (*TONDepositDispatchNotSent) Error() string {
	return "finalized TON deposit dispatch skipped its only send"
}
func (*TONDepositDispatchNotSent) Unwrap() error { return ErrExecutionFailed }

// The caller has already verified the finalized transaction's external body
// against the original platform signature and checked that it has no outputs.
func verifySkippedDepositDispatch(e chainassets.TONEvidence, r chainassets.TONDepositRelay, tx tonTransaction) error {
	if *tx.Block.Workchain != 0 || tx.Hash != tx.TraceID || !nullOrAbsent(e.Parent) || !nullOrAbsent(e.Transaction) || !nullOrAbsent(e.Trace) {
		return bad("inconsistent TON deposit dispatch or downstream evidence")
	}
	head, err := tonFinalHead(chainassets.TONTestnet, e.Masterchain)
	if err != nil {
		return err
	}
	if tx.MCSeqno > head || nullOrAbsent(e.Block) {
		return ErrUnconfirmed
	}
	if _, err := tonFinalBlock(chainassets.TONTestnet, tx, e.Block); err != nil {
		return err
	}
	if !tonSkippedSend(tx) {
		return ErrExecutionFailed
	}
	payer, delta, err := tonCostDelta(e.Dispatch)
	if err != nil {
		return err
	}
	actions := payer.Description.Action
	if payer.Original != "active" || payer.End != "active" || actions.Total == nil || *actions.Total != 1 || actions.Special == nil || *actions.Special != 0 || len(payer.Before.Extra) != 0 || len(payer.After.Extra) != 0 {
		return bad("unexpected platform state or skipped deposit action count")
	}
	code, before, after, err := r.PlatformDispatchStates(tx.Now)
	if err != nil {
		return err
	}
	matches := func(state tonCostState, data string) bool {
		c, e1 := tonHash(state.CodeHash)
		h, e2 := tonHash(state.DataHash)
		return e1 == nil && e2 == nil && c == code && h == data
	}
	if !matches(payer.Before, before) || !matches(payer.After, after) {
		return bad("original W5 sequence not consumed by skipped deposit")
	}
	total, err := tonNumber(tx.TotalFees, 120, true)
	if err != nil || !total.IsInt64() || new(big.Int).Neg(delta).Cmp(total) != 0 {
		return bad("skipped deposit fee differs from platform balance change")
	}
	storage, err := tonPlatformStorage(tx)
	if err != nil {
		return err
	}
	return &TONDepositDispatchNotSent{FeeNano: total.Int64(), PlatformStorageNano: storage}
}
