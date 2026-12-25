package chainreceipt

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// Both shortfall matching and whole refunds require a direct transfer by the original payer.
// In particular, a Transfer log alone cannot distinguish transfer from a relay.
func directBaseTransferTime(q *model.ChainReceiveRequest, hash string, height int64, raw string, event Event) (int64, bool) {
	req := BaseRequest{Network: chainassets.BaseSepolia, Hash: hash, AssetID: event.AssetID, Recipient: event.RecipientOwner, Atoms: event.Atoms}
	var proof chainassets.BaseEvidence
	var signed types.Transaction
	if !hexData(hash, 32) || json.Unmarshal([]byte(raw), &proof) != nil || json.Unmarshal(proof.Transaction, &signed) != nil ||
		signed.To() == nil || signed.Hash().Hex() != hash || signed.ChainId().Cmp(big.NewInt(chainassets.BaseSepoliaChainID)) != 0 {
		return 0, false
	}
	sender, err := types.Sender(types.LatestSignerForChainID(signed.ChainId()), &signed)
	if err != nil || strings.ToLower(sender.Hex()) != q.PayerOwner {
		return 0, false
	}
	asset := chainassets.Asset{ID: event.AssetID, Origin: chainassets.Native, Decimals: 18}
	switch event.AssetID {
	case chainassets.BaseSepoliaETH:
		if event.Kind != EVMValue || len(signed.Data()) != 0 || strings.ToLower(signed.To().Hex()) != req.Recipient || signed.Value().String() != req.Atoms {
			return 0, false
		}
	case baseusdc.AssetID:
		to, n, ok := baseusdc.ParseTransfer(&signed)
		if event.Kind != EVMLog || !ok || strings.ToLower(to.Hex()) != req.Recipient || n.String() != req.Atoms {
			return 0, false
		}
		asset.Origin, asset.Decimals, asset.Contract = chainassets.Issuer, 6, baseusdc.SepoliaContract
	default:
		return 0, false
	}
	// Leave LogIndex nil so verification requires one unique Transfer. Its
	// actual index, contract, owners and quantity must match the stored event.
	receipt, err := verifyBase(req, asset, proof)
	if err != nil || receipt.Transaction.FeePayer != q.PayerOwner || receipt.Transaction.Slot != height || receipt.Event != event {
		return 0, false
	}
	when, _, err := ReceiveEvidence(EventKey{Network: req.Network}, raw, SingleUseAddress)
	return when, err == nil
}

// verifyBase also checks each transaction's position in its finalized block.
func sameBlockOrder(first, second string) bool {
	var a, b struct{ Transaction baseTransaction }
	if json.Unmarshal([]byte(first), &a) != nil || json.Unmarshal([]byte(second), &b) != nil || !strings.EqualFold(a.Transaction.BlockHash, b.Transaction.BlockHash) {
		return false
	}
	i, e1 := quantity(a.Transaction.TransactionIndex)
	j, e2 := quantity(b.Transaction.TransactionIndex)
	return e1 == nil && e2 == nil && i.Cmp(j) < 0
}

func BaseShortfallDelivery(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, p SupplementPart, verified Receipt) (int64, bool, error) {
	var part SupplementPart
	t, ev := verified.Transaction, verified.Event
	err := tx.QueryRowCtx(ctx, &part, `SELECT e.*,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route`+CollectionSources+`
 AND a.id=? AND x.signature=? AND x.network=? AND x.slot=? AND x.fee_atoms=? AND x.fee_payer=?
 AND e.instruction_index=? AND e.event_kind=? AND c.id IS NULL AND z.event_id IS NULL AND src.id IS NULL FOR UPDATE`,
		q.AddressId, t.Signature, chainassets.BaseSepolia, t.Slot, t.FeeAtoms, t.FeePayer, ev.Instruction, ev.Kind)
	if err != nil {
		return 0, false, err
	}
	due, err := MerchantShortfall(q, p.AmountAtoms)
	if err != nil || eventFacts(&part.ChainTransferEvent) != ev || ev.SourceOwner != q.PayerOwner || ev.RecipientOwner != p.RecipientOwner || ev.AssetID != q.AssetId || ev.Atoms != due {
		return 0, false, ErrReceiveMismatch
	}
	when, _, err := ReceiveEvidence(EventKey{Network: t.Network, Signature: t.Signature, Kind: ev.Kind, Index: ev.Instruction}, part.Evidence, part.Route)
	if err != nil {
		return 0, false, err
	}
	return part.Id, orderedParts(t.Network, p, part) && when >= q.OpensAt && when < q.ExpiresAt, nil
}
