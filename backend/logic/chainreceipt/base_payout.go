package chainreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// BasePayoutFailure is constructed only for the original signed direct payout
// after canonical finality, status zero, reverted value and historical gas verification.
type BasePayoutFailure struct {
	transaction Transaction
	evidence    string
}

func (f *BasePayoutFailure) Transaction() Transaction { return f.transaction }
func (f *BasePayoutFailure) EvidenceJSON() string     { return f.evidence }
func (f *BasePayoutFailure) Error() string {
	return ErrExecutionFailed.Error() + ": " + f.transaction.Signature
}
func (f *BasePayoutFailure) Unwrap() error { return ErrExecutionFailed }

// Only explicit absence of both RPC results can allow replay of the original bytes.
var ErrBaseHashAbsent = errors.New("Base transaction and receipt both absent")

func (s *BaseService) RecordNativePayout(ctx context.Context, hash, sender, recipient, wei string) (Stored, error) {
	asset := chainassets.Asset{ID: chainassets.BaseSepoliaETH, Origin: chainassets.Native, Decimals: 18}
	return s.recordBasePayout(ctx, hash, sender, recipient, wei, asset, true)
}

func (s *BaseService) RecordUSDCPayout(ctx context.Context, hash, sender, recipient, atoms string) (Stored, error) {
	return s.RecordUSDCPayoutOutcome(ctx, hash, sender, recipient, atoms, false)
}

// Verify the cost of a final revert when the calling payout needs a terminal failure outcome.
func (s *BaseService) RecordUSDCPayoutOutcome(ctx context.Context, hash, sender, recipient, atoms string, verifyFailedCost bool) (Stored, error) {
	asset := chainassets.Asset{ID: baseusdc.AssetID, Contract: baseusdc.SepoliaContract, Origin: chainassets.Issuer, Decimals: 6}
	return s.recordBasePayout(ctx, hash, sender, recipient, atoms, asset, verifyFailedCost)
}

func (s *BaseService) recordBasePayout(ctx context.Context, hash, sender, recipient, atoms string, asset chainassets.Asset, verifyFailedCost bool) (Stored, error) {
	const network = chainassets.BaseSepolia
	hash, recipient = strings.ToLower(hash), strings.ToLower(recipient)
	r := BaseRequest{Network: network, Hash: hash, AssetID: asset.ID, Recipient: recipient, Atoms: atoms}
	if !hexData(hash, 32) || !hexData(sender, 20) || !hexData(recipient, 20) || !decimal256(atoms) {
		return Stored{}, ErrInvalidRequest
	}
	var evidence chainassets.BaseEvidence
	saved, err := model.NewChainObservedTransactionModel(s.store.conn).FindOneByNetworkSignature(ctx, network, hash)
	switch {
	case err == nil:
		err = json.Unmarshal([]byte(saved.EvidenceJson), &evidence)
		if err != nil || null(evidence.Transaction) || null(evidence.Receipt) {
			return Stored{}, bad("invalid stored Base payout evidence")
		}
	case errors.Is(err, model.ErrNotFound):
		evidence, err = s.verifier.source.ReadBaseEvidence(ctx, network, hash)
		if err == nil && null(evidence.Transaction) && null(evidence.Receipt) {
			return Stored{}, ErrBaseHashAbsent
		}
	}
	if err != nil {
		return Stored{}, err
	}
	if null(evidence.Transaction) || null(evidence.Receipt) {
		return Stored{}, ErrUnconfirmed
	}
	// Recompute the signed transaction hash from the node's typed fields.
	var tx types.Transaction
	if json.Unmarshal(evidence.Transaction, &tx) != nil || tx.Type() != types.DynamicFeeTxType || tx.Hash().Hex() != hash {
		return Stored{}, bad("Base payout signed transaction differs from authorization")
	}
	author, err := types.Sender(types.NewLondonSigner(big.NewInt(chainassets.BaseSepoliaChainID)), &tx)
	if err != nil || author != common.HexToAddress(sender) || len(tx.AccessList()) != 0 {
		return Stored{}, bad("unexpected Base payout signer or access list")
	}
	if asset.ID == baseusdc.AssetID {
		dest, amount, ok := baseusdc.ParseTransfer(&tx)
		if !ok || dest != common.HexToAddress(recipient) || amount.String() != atoms {
			return Stored{}, bad("Base payout calldata differs from authorized USDC transfer")
		}
	}
	var execution baseReceipt
	if json.Unmarshal(evidence.Receipt, &execution) != nil {
		return Stored{}, bad("invalid Base payout receipt")
	}
	price, err := quantity(execution.EffectiveGasPrice)
	if err != nil || price.Cmp(tx.GasFeeCap()) > 0 {
		return Stored{}, bad("unexpected Base execution price")
	}
	failed := verifyFailedCost && execution.Status == "0x0"
	mode := baseTransferSuccess
	if failed {
		mode = baseRevertedPayout
	}
	receipt, err := verifyBaseOutcome(r, asset, evidence, mode)
	if err != nil {
		return Stored{}, err
	}
	if (!failed && !strings.EqualFold(receipt.Event.SourceOwner, sender)) || !strings.EqualFold(receipt.Transaction.FeePayer, sender) {
		return Stored{}, bad("Base payout sender differs from authorization")
	}
	if failed {
		raw, err := json.Marshal(evidence)
		if err != nil {
			return Stored{}, err
		}
		return Stored{}, &BasePayoutFailure{transaction: receipt.Transaction, evidence: string(raw)}
	}
	return s.store.record(ctx, receipt)
}
