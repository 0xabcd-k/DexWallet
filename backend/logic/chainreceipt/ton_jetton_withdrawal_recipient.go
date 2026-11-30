package chainreceipt

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
)

const jettonContractLocked = 45

func verifyJettonRecipientBounce(r TONJettonSentRequest, e chainassets.TONEvidence, steps map[string]jettonWithdrawalStep) error {
	dispatch, sent, err := verifyJettonDispatch(r, e)
	if err != nil {
		return err
	}
	rejected, err := tonOneTransaction(e.Transaction)
	if err != nil {
		return err
	}
	rejectedHash, err := tonHash(rejected.Hash)
	if err != nil {
		return err
	}
	root, mid, recv := steps[dispatch.Hash], steps[sent.Hash], steps[rejectedHash]
	if recv.tx.In == nil || len(*sent.Out) != 1 || len(*recv.tx.Out) != 1 || !tonRelayChild(sent, recv.tx, true) {
		return ErrConflict
	}
	if err = tonSuccessful(sent); err != nil {
		return err
	}
	if _, err = tonFinalBlock(chainassets.TONTestnet, recv.tx, e.Block); err != nil {
		return err
	}
	if err = verifyRecipientTransfer(r, e, recv.tx); err != nil {
		return err
	}
	if err = verifyJettonRejection(recv, recv.tx.In.Value, jettonContractLocked); err != nil {
		return err
	}

	var refund jettonWithdrawalStep
	for hash, step := range steps {
		if hash != root.tx.Hash && hash != mid.tx.Hash && hash != recv.tx.Hash {
			refund = step
		}
	}
	if refund.tx.In == nil || refund.tx.Account != r.Wallet || refund.tx.In.Init != nil || !isTrue(refund.tx.In.Bounced) ||
		!isFalse(refund.tx.In.Bounce) || len(*refund.tx.Out) != 0 || !linkedTONChild(recv.tx, refund.tx) {
		return bad("missing Jetton bounce at sending token wallet")
	}
	if err = verifyReturnedTransferBody(recv.tx.In, refund.tx.In); err != nil {
		return err
	}
	if err = tonSuccessful(refund.tx); err != nil {
		return err
	}

	// All four original transactions are already accounted for. A fifth row
	// claiming the same trace contradicts that complete single-order trace.
	if e.JettonHistory != nil {
		for _, raw := range e.JettonHistory.Transactions {
			var row struct {
				TraceID string `json:"trace_id"`
			}
			if json.Unmarshal(raw, &row) != nil {
				return ErrConflict
			}
			id, err := tonHash(row.TraceID)
			if err != nil || id == dispatch.Hash {
				return ErrConflict
			}
		}
	}
	tokenWallet, err := verifyJettonRefundBalance(r, mid, refund, e.JettonHistory)
	if err != nil {
		return err
	}
	fee, storage, err := recipientBounceCost(root, mid, recv, refund, tokenWallet)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return &TONWithdrawalFailure{facts: TONWithdrawalFailureFacts{TONSentRequest: r.TONSentRequest, AssetID: r.AssetID, SenderTx: dispatch.Hash,
		FeeNano: fee.String(), StorageNano: storage.String(), MasterchainSeqno: refund.tx.MCSeqno}, evidence: string(raw)}
}

func verifyRecipientTransfer(r TONJettonSentRequest, e chainassets.TONEvidence, recv tonTransaction) error {
	derived, err := tonDerivedWallet(e.Wallet, chainassets.TONTestnet)
	if err != nil || derived != recv.Account || recv.In.Init == nil {
		return ErrConflict
	}
	init, err := tonCell(recv.In.Init.Body)
	if err != nil {
		return err
	}
	hash, err := tonHash(recv.In.Init.Hash)
	if err != nil || hash != hex.EncodeToString(init.Hash()) || hash != strings.TrimPrefix(derived, "0:") {
		return ErrConflict
	}
	var state tlb.StateInit
	if err = tonPayload(init, &state); err != nil || state.Code == nil || base64.StdEncoding.EncodeToString(state.Code.Hash()) != chainassets.TONTestUSDTWalletCode {
		return ErrConflict
	}
	from, err := address.ParseRawAddr(r.Sender)
	if err != nil {
		return ErrInvalidRequest
	}
	to, err := address.ParseRawAddr(r.Recipient)
	if err != nil {
		return ErrInvalidRequest
	}
	master, err := address.ParseRawAddr(r.Master)
	if err != nil {
		return ErrInvalidRequest
	}
	if chainassets.TONStablecoinWalletAddress(from, master, state.Code).StringRaw() != r.Wallet ||
		chainassets.TONStablecoinWalletAddress(to, master, state.Code).StringRaw() != derived {
		return ErrConflict
	}
	query, err := strconv.ParseUint(r.QueryID, 10, 64)
	if err != nil {
		return ErrInvalidRequest
	}
	amount, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return err
	}
	internal, _, _ := chainassets.TONJettonReceiptBodies(query, amount, from, from)
	if recv.In.Content.Hash != hex.EncodeToString(internal.Hash()) {
		return ErrConflict
	}
	return nil
}

func recipientBounceCost(root, mid, recv, refund jettonWithdrawalStep, tokenWallet *big.Int) (*big.Int, *big.Int, error) {
	if err := root.checkBalances(); err != nil {
		return nil, nil, err
	}
	if err := recv.checkBalances(); err != nil {
		return nil, nil, err
	}
	platformStorage, err := withdrawalPlatformStorage(root, mid, refund)
	if err != nil {
		return nil, nil, err
	}
	// An active rejected wallet may pay its own pre-existing storage debt.
	// It must receive no principal, notification or funding on this path.
	receiverStorage, err := tonNumber(recv.cost.Description.Storage.Collected, 120, false)
	if err != nil || recv.cost.Original != "active" || recv.cost.End != "active" || new(big.Int).Neg(recv.delta()).Cmp(receiverStorage) != 0 {
		return nil, nil, bad("unexplained rejected wallet balance change")
	}
	loss := new(big.Int).Neg(root.delta())
	loss.Sub(loss, tokenWallet)
	total := new(big.Int)
	for _, step := range []jettonWithdrawalStep{root, mid, recv, refund} {
		total.Add(total, tonStepCost(step.tx))
	}
	if total.Sub(total, receiverStorage).Cmp(loss) != 0 || loss.Cmp(platformStorage) < 0 {
		return nil, nil, bad("unexplained platform cost after Jetton return")
	}
	return loss.Sub(loss, platformStorage), platformStorage, nil
}
