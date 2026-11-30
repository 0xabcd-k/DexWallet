package chainreceipt

import (
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/tlb"
)

type jettonRefundHistoryNeeded struct {
	start, end uint64
	mcBefore   int64
}

func (*jettonRefundHistoryNeeded) Error() string {
	return "waiting for intervening Jetton wallet transactions"
}
func (*jettonRefundHistoryNeeded) Unwrap() error { return ErrUnconfirmed }

func verifyJettonRefundBalance(r TONJettonSentRequest, sent, refund jettonWithdrawalStep, history *chainassets.TONJettonWalletHistory) (*big.Int, error) {
	last, err := tonHash(sent.cost.After.Hash)
	next, nextErr := tonHash(refund.cost.Before.Hash)
	if err != nil || nextErr != nil {
		return nil, ErrConflict
	}
	if last == next {
		if history != nil || !consecutiveJettonSteps(sent, refund) {
			return nil, ErrConflict
		}
		if err = verifyRestoredJettonData(sent.cost.Before, refund.cost.After); err != nil {
			return nil, err
		}
		return treasuryWithdrawalDelta(sent, refund)
	}
	// State hash and account transaction predecessor must agree about a gap.
	prev, err := tonHash(refund.cost.PreviousHash)
	if err != nil || prev == sent.tx.Hash || refund.cost.PreviousLT == sent.tx.LT {
		return nil, ErrConflict
	}
	if history == nil {
		first, _ := strconv.ParseUint(sent.tx.LT, 10, 64)
		lastLT, _ := strconv.ParseUint(refund.tx.LT, 10, 64)
		return nil, &jettonRefundHistoryNeeded{first, lastLT, sent.tx.MCSeqno - 1}
	}
	return replayJettonRefund(r, sent, refund, history)
}

// Replay this wallet only. The opening and closing data hashes commit to the
// actual balances. Only the two original steps contribute to this order's TON cost.
func replayJettonRefund(r TONJettonSentRequest, sent, refund jettonWithdrawalStep, h *chainassets.TONJettonWalletHistory) (*big.Int, error) {
	if len(h.Transactions) == 0 {
		return nil, ErrUnconfirmed
	}
	start, err := tonCell(h.InitialData)
	if err != nil {
		return nil, err
	}
	hash, err := tonHash(sent.cost.Before.DataHash)
	if err != nil || hash != hex.EncodeToString(start.Hash()) {
		return nil, bad("snapshot differs from pre-transfer wallet data")
	}
	var data chainassets.TONStablecoinWalletData
	if tonPayload(start, &data) != nil || data.Owner == nil || data.Master == nil || data.Owner.StringRaw() != r.Sender || data.Master.StringRaw() != r.Master {
		return nil, ErrConflict
	}
	balance, err := sent.cost.Before.amount("active")
	if err != nil {
		return nil, err
	}
	original, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return nil, err
	}
	steps := []jettonWithdrawalStep{sent}
	for _, raw := range h.Transactions {
		var step jettonWithdrawalStep
		if json.Unmarshal(raw, &step.tx) != nil || json.Unmarshal(raw, &step.cost) != nil {
			return nil, bad("invalid intervening Jetton transaction")
		}
		if err = normalizeTONTransaction(chainassets.TONTestnet, &step.tx, false); err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	steps = append(steps, refund)
	for i, step := range steps {
		if step.tx.Account != r.Wallet || *step.tx.Block.Workchain != 0 || step.cost.Original != "active" || step.cost.End != "active" {
			return nil, ErrConflict
		}
		if i > 0 && !consecutiveJettonSteps(steps[i-1], step) {
			previous, e1 := tonNumber(step.cost.PreviousLT, 64, true)
			earlier, _ := tonNumber(steps[i-1].tx.LT, 64, true)
			later, _ := tonNumber(step.tx.LT, 64, true)
			if e1 == nil && earlier.Cmp(previous) < 0 && previous.Cmp(later) < 0 {
				return nil, ErrUnconfirmed
			}
			return nil, bad("conflicting Jetton account history")
		}
		if err = tonSuccessful(step.tx); err != nil {
			return nil, err
		}
		if err = matchJettonHistoryState(step.cost.Before, data, balance); err != nil {
			return nil, err
		}
		delta, err := jettonTokenDelta(step.tx, r)
		if err != nil {
			return nil, err
		}
		if i == 0 && new(big.Int).Neg(delta).Cmp(original) != 0 || i == len(steps)-1 && delta.Cmp(original) != 0 {
			return nil, ErrConflict
		}
		amount := new(big.Int).Add(data.Tokens.Nano(), delta)
		if amount.Sign() < 0 || amount.BitLen() > 120 {
			return nil, ErrConflict
		}
		data.Tokens, err = tlb.FromNano(amount, 6)
		if err != nil {
			return nil, err
		}
		balance.Add(balance, step.delta())
		if balance.Sign() < 0 {
			return nil, ErrConflict
		}
		if err = matchJettonHistoryState(step.cost.After, data, balance); err != nil {
			return nil, err
		}
	}
	// Sparse intermediate rows may expose only the account hash. Require
	// independently indexed code, data and native balance at both endpoints.
	for _, state := range []tonCostState{sent.cost.Before, refund.cost.After} {
		if state.CodeHash == "" || state.DataHash == "" {
			return nil, ErrUnconfirmed
		}
		if _, err = state.amount("active"); err != nil {
			return nil, err
		}
	}
	return new(big.Int).Add(sent.delta(), refund.delta()), nil
}

func consecutiveJettonSteps(a, b jettonWithdrawalStep) bool {
	old, err := tonHash(b.cost.PreviousHash)
	after, e1 := tonHash(a.cost.After.Hash)
	before, e2 := tonHash(b.cost.Before.Hash)
	ltA, _ := strconv.ParseUint(a.tx.LT, 10, 64)
	ltB, _ := strconv.ParseUint(b.tx.LT, 10, 64)
	return err == nil && e1 == nil && e2 == nil && after == before && old == a.tx.Hash && b.cost.PreviousLT == a.tx.LT && ltB > ltA && b.tx.MCSeqno >= a.tx.MCSeqno
}

func matchJettonHistoryState(s tonCostState, data chainassets.TONStablecoinWalletData, balance *big.Int) error {
	if len(s.Extra) != 0 {
		return ErrConflict
	}
	if s.CodeHash != "" {
		code, err := tonHash(s.CodeHash)
		expected, _ := tonHash(chainassets.TONTestUSDTWalletCode)
		if err != nil || code != expected {
			return ErrConflict
		}
	}
	if s.DataHash != "" {
		c, err := tlb.ToCell(data)
		h, he := tonHash(s.DataHash)
		if err != nil || he != nil || h != hex.EncodeToString(c.Hash()) {
			return bad("Jetton token balance differs from account history")
		}
	}
	if s.Status != nil || !nullOrAbsent(s.Balance) {
		observed, err := s.amount("active")
		if err != nil || observed.Cmp(balance) != 0 {
			return bad("TON balance differs from Jetton account history")
		}
	}
	return nil
}

func jettonTokenDelta(tx tonTransaction, r TONJettonSentRequest) (*big.Int, error) {
	body, err := tonBody(tx.In)
	if err != nil {
		return nil, err
	}
	s := body.BeginParse()
	op, err := s.LoadUInt(32)
	if err != nil {
		return nil, err
	}
	if isTrue(tx.In.Bounced) {
		if op != tonBouncePrefix || !isFalse(tx.In.Bounce) {
			return nil, ErrConflict
		}
		op, err = s.LoadUInt(32)
		if err != nil || op != tonInternalTransferOpcode {
			return nil, ErrUnsupported
		}
	} else if op != tonInternalTransferOpcode && op != tonJettonTransferOpcode {
		return nil, ErrUnsupported
	}
	if _, err = s.LoadUInt(64); err != nil {
		return nil, err
	}
	amount, err := s.LoadBigCoins()
	if err != nil {
		return nil, err
	}
	if op == tonJettonTransferOpcode {
		if tx.In.Source != r.Sender && tx.In.Source != r.Master {
			return nil, ErrConflict
		}
		return amount.Neg(amount), nil
	}
	return amount, nil
}
