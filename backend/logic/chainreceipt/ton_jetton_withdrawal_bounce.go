package chainreceipt

import (
	"bytes"
	"encoding/json"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

// The pinned stablecoin wallet checks its token balance before creating the
// recipient transfer. Exit 47 with a finalized bounce is a treasury shortfall.
const jettonBalanceError = 47

func verifyJettonInventoryBounce(r TONJettonSentRequest, e chainassets.TONEvidence, steps map[string]jettonWithdrawalStep) error {
	dispatch, rejected, err := verifyJettonDispatch(r, e)
	if err != nil {
		return err
	}
	root, mid := steps[dispatch.Hash], steps[rejected.Hash]
	var refund jettonWithdrawalStep
	for hash, step := range steps {
		if hash != dispatch.Hash && hash != rejected.Hash {
			refund = step
		}
	}
	if refund.tx.In == nil || refund.tx.Account != r.Sender || len(*refund.tx.Out) != 0 || len(*rejected.Out) != 1 ||
		!isTrue(refund.tx.In.Bounced) || !isFalse(refund.tx.In.Bounce) || refund.tx.In.Init != nil ||
		refund.tx.In.Value == "0" || !linkedTONChild(rejected, refund.tx) {
		return bad("unproven Jetton bounce to the original treasury")
	}
	last, err := tonOneTransaction(e.Transaction)
	if err != nil {
		return err
	}
	lastHash, err := tonHash(last.Hash)
	if err != nil || lastHash != refund.tx.Hash {
		return ErrConflict
	}
	if _, err = tonFinalBlock(chainassets.TONTestnet, refund.tx, e.Block); err != nil {
		return err
	}
	if err = tonNativeCredit(refund.tx); err != nil {
		return err
	}
	if err = verifyJettonBalanceRejection(mid, r.AttachTON); err != nil {
		return err
	}
	if err = verifyReturnedTransferBody(rejected.In, refund.tx.In); err != nil {
		return err
	}
	if err = mid.checkBalances(); err != nil {
		return err
	}
	treasury, err := treasuryWithdrawalDelta(root, refund)
	if err != nil {
		return err
	}
	storage, err := withdrawalPlatformStorage(root, mid, refund)
	if err != nil {
		return err
	}
	net := new(big.Int).Neg(treasury)
	net.Sub(net, mid.delta())
	total := new(big.Int).Add(tonStepCost(dispatch), tonStepCost(rejected))
	total.Add(total, tonStepCost(refund.tx))
	if net.Cmp(total) != 0 || total.Cmp(storage) < 0 {
		return bad("Jetton bounce costs differ from wallet losses")
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return &TONWithdrawalFailure{facts: TONWithdrawalFailureFacts{TONSentRequest: r.TONSentRequest, AssetID: r.AssetID, SenderTx: dispatch.Hash,
		FeeNano: net.Sub(net, storage).String(), StorageNano: storage.String(), MasterchainSeqno: refund.tx.MCSeqno, PlatformShortfall: true}, evidence: string(raw)}
}

func verifyJettonBalanceRejection(mid jettonWithdrawalStep, attachment string) error {
	rejected := mid.tx
	d := rejected.Description
	var bounce struct{ Type string }
	if d.Type != "ord" || !isTrue(d.Aborted) || !isFalse(d.Destroyed) || d.Compute == nil || !isFalse(d.Compute.Skipped) ||
		!isFalse(d.Compute.Success) || d.Compute.ExitCode == nil || *d.Compute.ExitCode != jettonBalanceError || d.Action != nil ||
		json.Unmarshal(d.Bounce, &bounce) != nil || bounce.Type != "ok" {
		return bad("unrecognized Jetton wallet failure")
	}
	if d.Credit == nil || d.Credit.Credit != attachment || len(d.Credit.Extra) != 0 {
		return bad("unexpected Jetton attachment credit")
	}
	// Only this wallet implementation's exit code can establish platform fault.
	code, _ := tonHash(chainassets.TONTestUSDTWalletCode)
	before, err := tonHash(mid.cost.Before.CodeHash)
	if err != nil || before != code {
		return ErrConflict
	}
	after, err := tonHash(mid.cost.After.CodeHash)
	if err != nil || after != code {
		return ErrConflict
	}
	before, err = tonHash(mid.cost.Before.DataHash)
	if err != nil {
		return err
	}
	after, err = tonHash(mid.cost.After.DataHash)
	if err != nil || before != after {
		return bad("Jetton wallet data changed after rejection")
	}
	return nil
}

func verifyReturnedTransferBody(transfer, bounce *tonMessage) error {
	original, err := tonBody(transfer)
	if err != nil {
		return err
	}
	returned, err := tonBody(bounce)
	if err != nil {
		return err
	}
	bits := returned.BeginParse()
	const bouncePrefix = 0xffffffff
	tag, err := bits.LoadUInt(32)
	if err != nil || tag != bouncePrefix || bits.BitsLeft() != 256 || bits.RefsNum() != 0 {
		return ErrConflict
	}
	prefix, err := original.BeginParse().LoadSlice(256)
	if err != nil {
		return err
	}
	copyPrefix, err := bits.LoadSlice(256)
	if err != nil || !bytes.Equal(prefix, copyPrefix) {
		return ErrConflict
	}
	return nil
}
