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

func (f *TRONPayoutFailure) Error() string            { return "solidified Nile withdrawal failed" }
func (f *TRONPayoutFailure) Unwrap() error            { return ErrExecutionFailed }
func (f *TRONPayoutFailure) Transaction() Transaction { return f.transaction }
func (f *TRONPayoutFailure) EvidenceJSON() string     { return f.evidence }

// Called after verifying the genesis, signed raw-data hash, inclusion and solid head.
func verifyNileWithdrawalFailure(r TRONRequest, e chainassets.TRONEvidence, sender, signature string, tx tronTransaction, info tronInfo, blockID string, digest [32]byte) error {
	ret := tx.Ret[0]
	v := tx.Raw.Contracts[0].Parameter.Value
	from, err := tronAddress(v.Owner)
	if err != nil || from != sender {
		return bad("failed Nile withdrawal sender differs")
	}
	if r.AssetID == chainassets.NileWithdrawalUSDT {
		if len(info.Logs) != 0 || info.Receipt.Result != ret.ContractRet || (ret.Ret != "" && ret.Ret != "FAILED" && ret.Ret != "SUCESS") {
			return bad("uncorroborated Nile USDT failure")
		}
		switch ret.ContractRet {
		case "REVERT", "OUT_OF_ENERGY", "OUT_OF_TIME", "TRANSFER_FAILED", "BAD_JUMP_DESTINATION", "OUT_OF_MEMORY", "PRECOMPILED_CONTRACT", "STACK_TOO_SMALL", "STACK_TOO_LARGE", "ILLEGAL_OPERATION", "STACK_OVERFLOW", "JVM_STACK_OVER_FLOW", "INVALID_CODE":
		default:
			return bad("unrecognized Nile VM failure")
		}
	} else {
		if ret.Ret != "FAILED" || (ret.ContractRet != "" && ret.ContractRet != "DEFAULT" && ret.ContractRet != "TRANSFER_FAILED") || (info.Receipt.Result != "" && info.Receipt.Result != "DEFAULT" && info.Receipt.Result != "TRANSFER_FAILED") {
			return bad("uncorroborated native TRX failure")
		}
		to, err := tronAddress(v.To)
		if err != nil || to != r.Recipient || strconv.FormatInt(int64(v.Amount), 10) != r.Atoms {
			return bad("failed TRX transfer differs from order")
		}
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

func checkNileWithdrawalToken(r TRONRequest, tx tronTransaction, info tronInfo, transaction json.RawMessage) error {
	contract := tx.Raw.Contracts[0]
	if contract.Type != tronTriggerContract {
		return bad("unexpected Nile USDT contract type")
	}
	if err := checkPayoutCall(r, chainassets.NileDepositUSDTContract, contract); err != nil {
		return err
	}
	var wire struct {
		Raw struct {
			Limit tronCounter `json:"fee_limit"`
		} `json:"raw_data"`
	}
	c := info.Receipt
	if json.Unmarshal(transaction, &wire) != nil || int64(wire.Raw.Limit) != r.signedEnergyLimitSun || c.EnergyFee > wire.Raw.Limit ||
		c.EnergyFee > info.Fee || c.NetFee != info.Fee-c.EnergyFee || (tx.Ret[0].Fee != 0 && tx.Ret[0].Fee != info.Fee) ||
		c.OriginEnergyUsage != 0 || (c.EnergyFee > 0) != (c.EnergyUsageTotal > c.EnergyUsage) || c.EnergyUsage > c.EnergyUsageTotal || c.EnergyPenaltyTotal > c.EnergyUsageTotal ||
		(c.EnergyUsageTotal == 0 && (info.Result != "FAILED" || c.EnergyFee != 0)) {
		return bad("inconsistent Nile USDT Energy or bandwidth costs")
	}
	return nil
}
