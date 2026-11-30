package chainreceipt

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/tronnative"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type TRONPayoutFailure struct {
	transaction Transaction
	evidence    string
}

func (f *TRONPayoutFailure) Error() string            { return "solidified Nile TRX withdrawal failed" }
func (f *TRONPayoutFailure) Unwrap() error            { return ErrExecutionFailed }
func (f *TRONPayoutFailure) Transaction() Transaction { return f.transaction }
func (f *TRONPayoutFailure) EvidenceJSON() string     { return f.evidence }

// Called after verifying the genesis, signed raw-data hash, inclusion and solid head.
func verifyNileWithdrawalFailure(r TRONRequest, e chainassets.TRONEvidence, sender, signature string, tx tronTransaction, info tronInfo, blockID string, digest [32]byte) error {
	ret := tx.Ret[0]
	if ret.Ret != "FAILED" || (ret.ContractRet != "" && ret.ContractRet != "DEFAULT" && ret.ContractRet != "TRANSFER_FAILED") ||
		(info.Receipt.Result != "" && info.Receipt.Result != "DEFAULT" && info.Receipt.Result != "TRANSFER_FAILED") {
		return bad("uncorroborated native TRX failure")
	}
	v := tx.Raw.Contracts[0].Parameter.Value
	from, err := tronAddress(v.Owner)
	to, toErr := tronAddress(v.To)
	if err != nil || toErr != nil || from != sender || to != r.Recipient || strconv.FormatInt(int64(v.Amount), 10) != r.Atoms {
		return bad("failed TRX transfer differs from order")
	}
	var signed struct{ Signature []string }
	if json.Unmarshal(e.Transaction, &signed) != nil || len(signed.Signature) != 1 || !strings.EqualFold(signed.Signature[0], signature) {
		return bad("failed TRX transfer signature differs")
	}
	if _, err = tronnative.VerifyOwner(sender, digest, signature); err != nil {
		return bad("failed TRX owner signature invalid")
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return &TRONPayoutFailure{transaction: Transaction{Network: chainassets.TRONNile, Signature: r.Hash, Slot: int64(info.Height), BlockHash: blockID, FeePayer: sender, FeeAtoms: strconv.FormatInt(int64(info.Fee), 10)}, evidence: string(data)}
}
