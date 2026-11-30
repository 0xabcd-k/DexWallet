package chainreceipt

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type TONWithdrawalWallet struct {
	PublicKey                    ed25519.PublicKey
	Subwallet, Seqno, ValidUntil uint32
}

// A finalized skipped payment or fully returned Jetton rejection can produce
// this proof. A missing recipient alone cannot.
type TONWithdrawalFailure struct {
	facts    TONWithdrawalFailureFacts
	evidence string
}
type TONWithdrawalFailureFacts struct {
	TONSentRequest
	AssetID, SenderTx, FeeNano, StorageNano string
	MasterchainSeqno                        int64
	PlatformShortfall                       bool
}

func (f *TONWithdrawalFailure) Error() string {
	return fmt.Sprintf("final TON withdrawal without delivery sender=%s tx=%s", f.facts.Sender, f.facts.SenderTx)
}
func (f *TONWithdrawalFailure) Unwrap() error                    { return ErrExecutionFailed }
func (f *TONWithdrawalFailure) Facts() TONWithdrawalFailureFacts { return f.facts }
func (f *TONWithdrawalFailure) EvidenceJSON() string             { return f.evidence }

func verifyTONWithdrawalFailure(r TONSentRequest, w TONWithdrawalWallet, e chainassets.TONEvidence, tx tonTransaction) error {
	to, err := address.ParseRawAddr(r.Recipient)
	if err != nil {
		return ErrInvalidRequest
	}
	atoms, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return err
	}
	return verifySkippedWithdrawal(r, w, e, tx, e.Parent, chainassets.TONTestnetNative, tonnative.Transfer(to, atoms))
}

func verifySkippedJetton(r TONJettonSentRequest, w TONWithdrawalWallet, e chainassets.TONEvidence, tx tonTransaction) error {
	if r.AssetID != chainassets.TONDepositTestUSDT || r.Master != chainassets.TONDepositTestMaster ||
		r.AttachTON != strconv.FormatInt(chainassets.TONJettonTransferNano, 10) || r.ForwardTON != "1" || !nullOrAbsent(e.Parent) || !nullOrAbsent(e.Trace) {
		return ErrConflict
	}
	derived, err := tonDerivedWallet(e.SenderWallet, chainassets.TONTestnet)
	if err != nil || derived != r.Wallet {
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
	atoms, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return err
	}
	query, err := strconv.ParseUint(r.QueryID, 10, 64)
	if err != nil {
		return ErrInvalidRequest
	}
	internal, err := tonnative.JettonTransfer(address.MustParseRawAddr(derived), to, from, atoms, big.NewInt(chainassets.TONJettonTransferNano), big.NewInt(1), query)
	if err != nil {
		return err
	}
	return verifySkippedWithdrawal(r.TONSentRequest, w, e, tx, e.Dispatch, r.AssetID, internal)
}

func verifySkippedWithdrawal(r TONSentRequest, w TONWithdrawalWallet, e chainassets.TONEvidence, tx tonTransaction, senderEvidence json.RawMessage, assetID string, payment *tlb.InternalMessage) error {
	const network = chainassets.TONTestnet
	if err := normalizeTONTransaction(network, &tx, true); err != nil {
		return err
	}
	if *tx.Block.Workchain != 0 || tx.Account != r.Sender || tx.In.Source != "" || tx.In.Init != nil || tx.In.Content.Hash != r.BodyHash || len(*tx.Out) != 0 {
		return ErrConflict
	}
	head, err := tonFinalHead(network, e.Masterchain)
	if err != nil {
		return err
	}
	if tx.MCSeqno > head {
		return ErrUnconfirmed
	}
	if _, err := tonFinalBlock(network, tx, e.Block); err != nil {
		return err
	}
	if !nullOrAbsent(e.Transaction) {
		return bad("unexpected recipient evidence for unsent TON withdrawal")
	}
	d := tx.Description
	if d.Type != "ord" || !isFalse(d.Aborted) || !isFalse(d.Destroyed) || !nullOrAbsent(d.Bounce) || d.Credit != nil || d.Compute == nil || !isFalse(d.Compute.Skipped) || !isTrue(d.Compute.Success) || d.Compute.ExitCode == nil || *d.Compute.ExitCode != 0 {
		return bad("unproven TON withdrawal execution")
	}
	a := d.Action
	if a == nil || !isTrue(a.Success) || !isTrue(a.Valid) || !isFalse(a.NoFunds) || a.Result == nil || *a.Result != 0 || a.Skipped == nil || *a.Skipped != 1 || a.Messages == nil || *a.Messages != 0 {
		return bad("TON payment action was not provably skipped")
	}
	payer, delta, err := tonCostDelta(senderEvidence)
	if err != nil {
		return err
	}
	if payer.Original != "active" || payer.End != "active" || payer.Description.Action.Total == nil || *payer.Description.Action.Total != 1 || payer.Description.Action.Special == nil || *payer.Description.Action.Special != 0 {
		return bad("unexpected TON wallet state or action count")
	}
	if err = verifySkippedWallet(r, w, tx, payer, payment); err != nil {
		return err
	}
	total, _ := tonNumber(tx.TotalFees, 120, false)
	storage, err := tonNumber(payer.Description.Storage.Collected, 120, false)
	if err != nil || storage.Cmp(total) > 0 || new(big.Int).Neg(delta).Cmp(total) != 0 {
		return bad("failed TON fees differ from treasury balance change")
	}
	remaining, _ := payer.After.amount("active") // tonCostDelta validated both balances.
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return &TONWithdrawalFailure{facts: TONWithdrawalFailureFacts{TONSentRequest: r, AssetID: assetID, SenderTx: tx.Hash, MasterchainSeqno: tx.MCSeqno,
		FeeNano: new(big.Int).Sub(total, storage).String(), StorageNano: storage.String(), PlatformShortfall: remaining.Cmp(payment.Amount.Nano()) < 0}, evidence: string(raw)}
}

func verifySkippedWallet(r TONSentRequest, w TONWithdrawalWallet, tx tonTransaction, payer tonCostTx, payment *tlb.InternalMessage) error {
	if len(w.PublicKey) != ed25519.PublicKeySize || w.Seqno == 0 || w.Seqno == math.MaxUint32 || tx.Now >= int64(w.ValidUntil) {
		return ErrConflict
	}
	init, err := wallet.GetStateInit(w.PublicKey, wallet.V4R2, w.Subwallet)
	if err != nil {
		return err
	}
	if init.CalcAddress(0).StringRaw() != r.Sender {
		return ErrConflict
	}
	payload, err := tonnative.Payload(w.Subwallet, w.ValidUntil, w.Seqno, payment)
	if err != nil {
		return err
	}
	body, err := tonBody(tx.In)
	if err != nil {
		return err
	}
	sig, err := body.BeginParse().LoadSlice(512)
	if err != nil || !ed25519.Verify(w.PublicKey, payload.Hash(), sig) {
		return ErrConflict
	}
	_, signed, err := tonnative.Envelope(init.CalcAddress(0), payload, sig)
	if err != nil || hex.EncodeToString(signed.Hash()) != r.BodyHash {
		return ErrConflict
	}
	// Rebuild the no-plugin V4R2 account data. The seqno transition prevents
	// this signed payment from being executed after the dollars are released.
	matches := func(state tonCostState, seqno uint32) bool {
		code, err := tonHash(state.CodeHash)
		if err != nil || code != hex.EncodeToString(init.Code.Hash()) {
			return false
		}
		hash, err := tonHash(state.DataHash)
		data := cell.BeginCell().MustStoreUInt(uint64(seqno), 32).MustStoreUInt(uint64(w.Subwallet), 32).MustStoreSlice(w.PublicKey, 256).MustStoreBoolBit(false).EndCell()
		return err == nil && hash == hex.EncodeToString(data.Hash())
	}
	if !matches(payer.Before, w.Seqno) || !matches(payer.After, w.Seqno+1) {
		return bad("failed TON payment did not consume original wallet seqno")
	}
	return nil
}
