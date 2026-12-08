package chainreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
)

// TONNativeWithdrawalCost describes a finalized delivery. All amounts are integer nanoton.
// The platform's own storage and the recipient's fees are separate from the chargeable fee.
type TONNativeWithdrawalCost struct {
	SenderTx          string `json:"senderTx"`
	RecipientTx       string `json:"recipientTx"`
	MessageHash       string `json:"messageHash"`
	SentNano          string `json:"sentNano"`
	PlatformFeeNano   string `json:"platformFeeNano"`
	StorageNano       string `json:"platformStorageNano"`
	ChargeableNano    string `json:"chargeablePlatformFeeNano"`
	RecipientFeeNano  string `json:"recipientFeeNano"`
	RecipientGainNano string `json:"recipientGainNano"`
}

// StoredNativeWithdrawalCost rechecks the original signed request against the archived
// receipt. A receipt from a listener or a prior reconciliation is equally usable.
func (s *TONService) StoredNativeWithdrawalCost(ctx context.Context, r TONSentRequest, recipientTx string) (TONNativeWithdrawalCost, error) {
	hash, err := tonHash(recipientTx)
	if err != nil {
		return TONNativeWithdrawalCost{}, ErrInvalidRequest
	}
	row, err := model.NewChainObservedTransactionModel(s.store.conn).FindOneByNetworkSignature(ctx, chainassets.TONTestnet, hash)
	if errors.Is(err, model.ErrNotFound) {
		return TONNativeWithdrawalCost{}, ErrUnconfirmed
	}
	if err != nil {
		return TONNativeWithdrawalCost{}, err
	}
	var evidence chainassets.TONEvidence
	if json.Unmarshal([]byte(row.EvidenceJson), &evidence) != nil {
		return TONNativeWithdrawalCost{}, bad("invalid stored TON withdrawal evidence")
	}
	receipt, costs, err := verifyTONNativeWithdrawalCost(r, evidence)
	if err != nil {
		return TONNativeWithdrawalCost{}, err
	}
	event, err := model.NewChainTransferEventModel(s.store.conn).FindOneByTransactionIdEventKindInstructionIndex(ctx, row.Id, TONIncoming, 0)
	if err != nil {
		return TONNativeWithdrawalCost{}, err
	}
	if transactionFacts(row) != receipt.Transaction || eventFacts(event) != receipt.Event {
		return TONNativeWithdrawalCost{}, ErrConflict
	}
	return costs, nil
}

// Keep the costing fields separate from tonTransaction. That struct also defines the
// fingerprint of previously recorded receipts, including receipts from other channels.
type tonCostState struct {
	Hash     string            `json:"hash"`
	CodeHash string            `json:"code_hash"`
	DataHash string            `json:"data_hash"`
	Status   *string           `json:"account_status"`
	Balance  json.RawMessage   `json:"balance"`
	Extra    map[string]string `json:"extra_currencies"`
}

func (s tonCostState) amount(status string) (*big.Int, error) {
	if status == "nonexist" {
		// TON Center represents the prior state of a new address with an explicit null balance.
		if s.Status == nil && string(s.Balance) == "null" && len(s.Extra) == 0 {
			return new(big.Int), nil
		}
		return nil, bad("unexpected balance for nonexistent TON wallet")
	}
	var raw string
	if s.Status == nil || *s.Status != status || json.Unmarshal(s.Balance, &raw) != nil {
		return nil, bad("missing or inconsistent TON transaction balance for " + status)
	}
	return tonNumber(raw, 120, false)
}

type tonCostTx struct {
	PreviousHash string       `json:"prev_trans_hash"`
	PreviousLT   string       `json:"prev_trans_lt"`
	Before       tonCostState `json:"account_state_before"`
	After        tonCostState `json:"account_state_after"`
	Original     string       `json:"orig_status"`
	End          string       `json:"end_status"`
	TotalFees    string       `json:"total_fees"`
	Description  struct {
		Action struct {
			Total   *int `json:"tot_actions"`
			Special *int `json:"spec_actions"`
		} `json:"action"`
		Storage struct {
			Collected string `json:"storage_fees_collected"`
		} `json:"storage_ph"`
	} `json:"description"`
	Out []struct {
		ForwardFee string `json:"fwd_fee"`
	} `json:"out_msgs"`
}

func tonCostDelta(raw json.RawMessage) (tonCostTx, *big.Int, error) {
	var page struct{ Transactions []tonCostTx }
	if json.Unmarshal(raw, &page) != nil || len(page.Transactions) != 1 {
		return tonCostTx{}, nil, bad("expected one TON transaction for fee accounting")
	}
	tx := page.Transactions[0]
	before, err := tx.Before.amount(tx.Original)
	if err != nil {
		return tx, nil, err
	}
	after, err := tx.After.amount(tx.End)
	if err != nil {
		return tx, nil, err
	}
	return tx, after.Sub(after, before), nil
}

func verifyTONNativeWithdrawalCost(r TONSentRequest, e chainassets.TONEvidence) (Receipt, TONNativeWithdrawalCost, error) {
	var zero TONNativeWithdrawalCost
	sent, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return Receipt{}, zero, ErrInvalidRequest
	}
	receipt, sender, message, err := verifyTONSent(r, e)
	if err != nil {
		return Receipt{}, zero, err
	}
	payer, delta, err := tonCostDelta(e.Parent)
	if err != nil {
		return Receipt{}, zero, fmt.Errorf("TON sender: %w", err)
	}
	receiver, gain, err := tonCostDelta(e.Transaction)
	if err != nil {
		return Receipt{}, zero, fmt.Errorf("TON recipient: %w", err)
	}
	active := receiver.Original == "active" && receiver.End == "active"
	undeployed := (receiver.Original == "uninit" || receiver.Original == "nonexist") && receiver.End == "uninit"
	if payer.Original != "active" || payer.End != "active" || !(active || undeployed) {
		return Receipt{}, zero, bad("unexpected TON withdrawal wallet state transition")
	}
	// verifyTONSent has already checked the unique outgoing message and these amounts.
	total, _ := tonNumber(payer.TotalFees, 120, false)
	forward, _ := tonNumber(payer.Out[0].ForwardFee, 120, false)
	receiveFee, _ := tonNumber(receipt.Transaction.FeeAtoms, 120, false)
	storage, err := tonNumber(payer.Description.Storage.Collected, 120, false)
	if err != nil || storage.Cmp(total) > 0 {
		return Receipt{}, zero, bad("invalid TON sender storage fee")
	}
	fee := new(big.Int).Add(total, forward)
	senderDebit := new(big.Int).Neg(delta)
	if new(big.Int).Add(sent, fee).Cmp(senderDebit) != 0 ||
		new(big.Int).Add(gain, receiveFee).Cmp(sent) != 0 {
		return Receipt{}, zero, bad("TON withdrawal fees do not reconcile to transaction balances")
	}
	return receipt, TONNativeWithdrawalCost{
		SenderTx: sender, RecipientTx: receipt.Transaction.Signature, MessageHash: message,
		SentNano: sent.String(), PlatformFeeNano: fee.String(), StorageNano: storage.String(),
		ChargeableNano: new(big.Int).Sub(fee, storage).String(), RecipientFeeNano: receiveFee.String(), RecipientGainNano: gain.String(),
	}, nil
}

// TONMerchantReturnNotSent is a finalized skip or a verified Jetton rejection with no outstanding transfer.
type TONMerchantReturnNotSent struct {
	SenderTx             string
	FeeNano, StorageNano int64
	PlatformShortfall    bool
}

func (f *TONMerchantReturnNotSent) Error() string {
	return "finalized TON merchant return did not deliver: " + f.SenderTx
}
func (f *TONMerchantReturnNotSent) Unwrap() error { return ErrExecutionFailed }

// VerifyTONMerchantReturn verifies the final delivery of the original signed return.
func VerifyTONMerchantReturn(r TONSentRequest, e chainassets.TONEvidence) (TONNativeWithdrawalCost, error) {
	return verifyTONMerchantReturn(r, e, nil)
}

// VerifyTONMerchantReturnAttempt also recognizes a finalized skipped send by the quoted W5.
// The caller reconstructs r.BodyHash from the stored platform signature on the same plan.
func VerifyTONMerchantReturnAttempt(r TONSentRequest, e chainassets.TONEvidence, q chainassets.DepositPreview, plan chainassets.TONMerchantReturn) (TONNativeWithdrawalCost, error) {
	return verifyTONMerchantReturn(r, e, func(at int64) (string, string, string, error) { return plan.PlatformStates(q, at) })
}

func verifyTONMerchantReturn(r TONSentRequest, e chainassets.TONEvidence, states func(int64) (string, string, string, error)) (TONNativeWithdrawalCost, error) {
	tx, err := tonOneTransaction(e.Parent)
	if errors.Is(err, ErrUnconfirmed) {
		return TONNativeWithdrawalCost{}, ErrTONDispatchAbsent
	}
	if err != nil {
		return TONNativeWithdrawalCost{}, err
	}
	if states != nil && tx.Out != nil && len(*tx.Out) == 0 {
		if err := normalizeTONTransaction(chainassets.TONTestnet, &tx, true); err != nil {
			return TONNativeWithdrawalCost{}, err
		}
		if tx.Account != r.Sender || tx.In.Source != "" || tx.In.Init != nil || tx.In.Content.Hash != r.BodyHash || !nullOrAbsent(e.Dispatch) {
			return TONNativeWithdrawalCost{}, ErrConflict
		}
		sent, err := tonNumber(r.Atoms, 120, true)
		if err != nil {
			return TONNativeWithdrawalCost{}, err
		}
		f, err := skippedW5Cost(e, e.Parent, tx, states)
		if err != nil {
			return TONNativeWithdrawalCost{}, err
		}
		return TONNativeWithdrawalCost{}, &TONMerchantReturnNotSent{SenderTx: tx.Hash, FeeNano: f.FeeNano, StorageNano: f.StorageNano, PlatformShortfall: f.remaining.Cmp(sent) < 0}
	}
	_, c, err := verifyTONNativeWithdrawalCost(r, e)
	return c, err
}
