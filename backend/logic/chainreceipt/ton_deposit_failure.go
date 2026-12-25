package chainreceipt

import (
	"encoding/json"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// Only the platform dispatch executed. These amounts describe the chain
// receipt, not a fee authorized against either user's USD balance.
type TONDepositDispatchNotSent struct {
	Slot, FeeNano, PlatformStorageNano int64
	PlatformShortfall                  bool
}

func (*TONDepositDispatchNotSent) Error() string {
	return "finalized TON deposit dispatch skipped its only send"
}
func (*TONDepositDispatchNotSent) Unwrap() error { return ErrExecutionFailed }

// The caller has already verified the finalized transaction's external body
// against the original platform signature and checked that it has no outputs.
func verifySkippedDepositDispatch(e chainassets.TONEvidence, r chainassets.TONDepositRelay, tx tonTransaction) error {
	if !nullOrAbsent(e.Parent) {
		return bad("unexpected downstream evidence for skipped deposit")
	}
	f, err := skippedW5Cost(e, e.Dispatch, tx, r.PlatformDispatchStates)
	if err != nil {
		return err
	}
	return &TONDepositDispatchNotSent{Slot: tx.MCSeqno, FeeNano: f.FeeNano, PlatformStorageNano: f.StorageNano, PlatformShortfall: f.remaining.Cmp(big.NewInt(r.RelayAttachedNano)) < 0}
}

type skippedW5 struct {
	FeeNano, StorageNano int64
	remaining            *big.Int
}

func skippedW5Cost(e chainassets.TONEvidence, raw json.RawMessage, tx tonTransaction, states func(int64) (string, string, string, error)) (skippedW5, error) {
	var f skippedW5
	if *tx.Block.Workchain != 0 || tx.Hash != tx.TraceID || !nullOrAbsent(e.Transaction) || !nullOrAbsent(e.Trace) {
		return f, bad("inconsistent skipped W5 dispatch or downstream evidence")
	}
	head, err := tonFinalHead(chainassets.TONTestnet, e.Masterchain)
	if err != nil {
		return f, err
	}
	if tx.MCSeqno > head || nullOrAbsent(e.Block) {
		return f, ErrUnconfirmed
	}
	if _, err := tonFinalBlock(chainassets.TONTestnet, tx, e.Block); err != nil {
		return f, err
	}
	if !tonSkippedSend(tx) {
		return f, ErrExecutionFailed
	}
	payer, delta, err := tonCostDelta(raw)
	if err != nil {
		return f, err
	}
	actions := payer.Description.Action
	if payer.Original != "active" || payer.End != "active" || actions.Total == nil || *actions.Total != 1 || actions.Special == nil || *actions.Special != 0 || len(payer.Before.Extra) != 0 || len(payer.After.Extra) != 0 {
		return f, bad("unexpected platform state or skipped W5 send action count")
	}
	code, before, after, err := states(tx.Now)
	if err != nil {
		return f, err
	}
	matches := func(state tonCostState, data string) bool {
		c, e1 := tonHash(state.CodeHash)
		h, e2 := tonHash(state.DataHash)
		return e1 == nil && e2 == nil && c == code && h == data
	}
	if !matches(payer.Before, before) || !matches(payer.After, after) {
		return f, bad("original W5 sequence not consumed by skipped W5 send")
	}
	total, err := tonNumber(tx.TotalFees, 120, true)
	if err != nil || !total.IsInt64() || new(big.Int).Neg(delta).Cmp(total) != 0 {
		return f, bad("skipped W5 send fee differs from platform balance change")
	}
	storage, err := tonPlatformStorage(tx)
	if err != nil {
		return f, err
	}
	remaining, _ := payer.After.amount("active") // tonCostDelta already validated this balance.
	return skippedW5{FeeNano: total.Int64(), StorageNano: storage, remaining: remaining}, nil
}
