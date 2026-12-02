package chainreceipt

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
)

type NileDepositUsage struct {
	Bandwidth, Energy int64
	Covered           bool
}

// The solidity receipt reports net_usage and TRX burned. It does not identify
// the delegator; the execution service checks the platform's stake before submit.
func VerifyNileDeposit(e chainassets.TRONEvidence, q chainassets.DepositPreview, signature string) (Receipt, NileDepositUsage, error) {
	t, err := q.NileDepositTransfer()
	if err != nil {
		return Receipt{}, NileDepositUsage{}, err
	}
	asset := chainassets.Asset{ID: chainassets.TRONNileTRX, Origin: chainassets.Native, Decimals: 6}
	r := TRONRequest{Network: chainassets.TRONNile, Hash: q.MessageSHA256, AssetID: asset.ID, Recipient: t.Recipient, Atoms: strconv.FormatInt(t.Sun, 10)}
	if t.TokenContract != "" {
		asset = chainassets.NileUSDT(t.TokenContract)
		r.AssetID, r.Atoms = asset.ID, t.TokenAtoms
	}
	var info tronInfo
	if err := json.Unmarshal(e.Info, &info); err != nil {
		return Receipt{}, NileDepositUsage{}, bad("invalid Nile deposit receipt")
	}
	// A terminal failure must agree with the signed transaction's block entry,
	// VM result and resource costs. A status from just one RPC response can be stale.
	var sender string
	if info.Result == "FAILED" {
		sender = t.Sender
		r.signedEnergyLimitSun = t.FeeLimitSun
	}
	receipt, err := verifyTRONOutcome(r, asset, e, sender, signature)
	var failure *TRONPayoutFailure
	if errors.As(err, &failure) {
		receipt.Transaction = failure.Transaction()
	} else if err != nil {
		if errors.Is(err, ErrUnconfirmed) && tronEmptyObject(e.Transaction) && tronEmptyObject(e.Info) {
			return Receipt{}, NileDepositUsage{}, ErrTRONSolidAbsent
		}
		if errors.Is(err, ErrExecutionFailed) {
			return Receipt{}, NileDepositUsage{}, bad("uncorroborated Nile deposit failure")
		}
		return Receipt{}, NileDepositUsage{}, err
	}
	var signed struct{ Signature []string }
	if decodeErr := json.Unmarshal(e.Transaction, &signed); decodeErr != nil {
		return Receipt{}, NileDepositUsage{}, decodeErr
	}
	if len(signed.Signature) != 1 || !strings.EqualFold(signed.Signature[0], signature) {
		return Receipt{}, NileDepositUsage{}, bad("solid Nile transfer differs from signed deposit")
	}
	res := info.Receipt
	usage := NileDepositUsage{Bandwidth: int64(res.NetUsage), Energy: int64(res.EnergyUsageTotal), Covered: res.EnergyUsage == res.EnergyUsageTotal && res.OriginEnergyUsage == 0 && res.EnergyFee == 0 && res.NetFee == 0}
	if failure != nil {
		return receipt, usage, ErrExecutionFailed
	}
	if receipt.Event.SourceOwner != t.Sender || receipt.Transaction.FeePayer != t.Sender {
		return Receipt{}, NileDepositUsage{}, bad("Nile deposit sender differs from signed transfer")
	}
	return receipt, usage, nil
}
