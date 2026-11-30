package chainreceipt

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/internal/tonnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/ton/wallet"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

type TONWithdrawalWallet struct {
	PublicKey                    ed25519.PublicKey
	Subwallet, Seqno, ValidUntil uint32
}

// Only a finalized sender transaction which consumed this signature and sent
// no messages can produce this proof. A missing recipient alone cannot.
type TONWithdrawalFailure struct {
	facts    TONWithdrawalFailureFacts
	evidence string
}
type TONWithdrawalFailureFacts struct {
	TONSentRequest
	SenderTx, FeeNano, StorageNano string
	MasterchainSeqno               int64
	PlatformShortfall              bool
}

func (f *TONWithdrawalFailure) Error() string {
	return fmt.Sprintf("final TON withdrawal skipped sender=%s tx=%s", f.facts.Sender, f.facts.SenderTx)
}
func (f *TONWithdrawalFailure) Unwrap() error                    { return ErrExecutionFailed }
func (f *TONWithdrawalFailure) Facts() TONWithdrawalFailureFacts { return f.facts }
func (f *TONWithdrawalFailure) EvidenceJSON() string             { return f.evidence }

func verifyTONWithdrawalFailure(r TONSentRequest, w TONWithdrawalWallet, e chainassets.TONEvidence, tx tonTransaction) error {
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
	payer, delta, err := tonCostDelta(e.Parent)
	if err != nil {
		return err
	}
	if payer.Original != "active" || payer.End != "active" || payer.Description.Action.Total == nil || *payer.Description.Action.Total != 1 || payer.Description.Action.Special == nil || *payer.Description.Action.Special != 0 {
		return bad("unexpected TON wallet state or action count")
	}
	sent, err := tonNumber(r.Atoms, 120, true)
	if err != nil {
		return err
	}
	if err = verifySkippedWallet(r, w, tx, payer, sent); err != nil {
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
	return &TONWithdrawalFailure{facts: TONWithdrawalFailureFacts{TONSentRequest: r, SenderTx: tx.Hash, MasterchainSeqno: tx.MCSeqno,
		FeeNano: new(big.Int).Sub(total, storage).String(), StorageNano: storage.String(), PlatformShortfall: remaining.Cmp(sent) < 0}, evidence: string(raw)}
}

func verifySkippedWallet(r TONSentRequest, w TONWithdrawalWallet, tx tonTransaction, payer tonCostTx, sent *big.Int) error {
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
	to, err := address.ParseRawAddr(r.Recipient)
	if err != nil {
		return ErrInvalidRequest
	}
	payload, err := tonnative.Payload(w.Subwallet, w.ValidUntil, w.Seqno, tonnative.Transfer(to, sent))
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
