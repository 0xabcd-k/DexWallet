package chainreceipt

import (
	"context"
	"database/sql"
	"errors"
	"math/big"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

func lessAtoms(a, b string) bool {
	return len(a) < len(b) || len(a) == len(b) && a < b
}

// MerchantShortfall keeps the same precision as the original receipt.
func MerchantShortfall(row *model.ChainReceiveRequest, paid string) (string, error) {
	expected, ok := new(big.Int).SetString(row.AmountAtoms, 10)
	n, valid := new(big.Int).SetString(paid, 10)
	if row.Purpose != ReceiveMerchantPayment || !ok || !valid || n.Sign() <= 0 || n.Cmp(expected) >= 0 {
		return "", ErrReceiveMismatch
	}
	return expected.Sub(expected, n).String(), nil
}

type SupplementPart struct {
	model.ChainTransferEvent
	Signature string `db:"signature"`
	Slot      int64  `db:"slot"`
	Evidence  string `db:"evidence_json"`
	Route     string `db:"route"`
	FeePayer  string `db:"fee_payer"`
}

// SupplementEligible applies the same receipt checks in P06 and under lock.
func SupplementEligible(network, route, feePayer string, q *model.ChainReceiveRequest, signature string, height int64, evidence string, ev Event) bool {
	if q.Purpose != ReceiveMerchantPayment || q.AssetId != ev.AssetID || q.PayerOwner != ev.SourceOwner {
		return false
	}
	if network == chainassets.TONTestnet {
		when, ok := directTONTransferTime(q, route, feePayer, signature, height, evidence, ev)
		return ok && when >= q.OpensAt && when < q.ExpiresAt
	}
	if route != SingleUseAddress || q.PaymentReference != "" || feePayer != ev.SourceOwner {
		return false
	}
	switch network {
	case chainassets.BaseSepolia:
		when, ok := directBaseTransferTime(q, signature, height, evidence, ev)
		return ok && decimal256(q.AmountAtoms) && when >= q.OpensAt && when < q.ExpiresAt
	case chainassets.SolanaDevnet:
		return key(q.PayerOwner, 32) && atoms(q.AmountAtoms) && solSupplementEligible(q, signature, evidence, ev)
	}
	return false
}

func orderedParts(network string, a, b SupplementPart) bool {
	if a.Signature == b.Signature {
		return false
	}
	if network == chainassets.TONTestnet {
		return a.Slot <= b.Slot && orderedTONReceipts(a.Evidence, b.Evidence)
	}
	if network == chainassets.BaseSepolia && a.Slot == b.Slot {
		return sameBlockOrder(a.Evidence, b.Evidence)
	}
	return a.Slot < b.Slot
}

// A receipt tagged for an independent merchant return cannot also pay this request.
func solSupplementEligible(q *model.ChainReceiveRequest, signature, evidence string, ev Event) bool {
	if ev.Kind != SolanaInstruction || !key(signature, 64) || !atoms(ev.Atoms) {
		return false
	}
	proof, ref, err := combinedMemo([]byte(evidence))
	if err != nil || ref != nil || proof.BlockTime <= 0 || proof.BlockTime < q.OpensAt || proof.BlockTime >= q.ExpiresAt {
		return false
	}
	if ev.AssetID == chainassets.SolanaDevnetSOL {
		return ev.ProgramID == SystemProgram && ev.Mint == "" && ev.Decimals == 9 && ev.SourceAccount == ev.SourceOwner && ev.RecipientAccount == ev.RecipientOwner
	}
	mint, ok := chainassets.SolanaTokenMint(ev.AssetID)
	if !ok || ev.ProgramID != TokenProgram || mint != ev.Mint || ev.Decimals != solanaspl.Decimals {
		return false
	}
	// Keep the balance delta attributable to one token instruction. An optional
	// idempotent creation of the recipient ATA is checked against the same mint.
	ixs := proof.Transaction.Message.Instructions
	if ev.Instruction < 0 || ev.Instruction >= len(ixs) || ixs[ev.Instruction].ProgramID != TokenProgram {
		return false
	}
	for i, ix := range ixs {
		if ix.ProgramID == TokenProgram && i != ev.Instruction {
			return false
		}
	}
	create := ev.Instruction > 0 && ixs[0].ProgramID == solanaspl.AssociatedProgram
	return proof.verifiedTokenMovement(ev, create)
}

// The caller holds the request lock. Both verified transfers must still be
// free of reservations. A shared TON address also requires the request memo
// in both receipts. No sponsored order or independent return may be paired.
func LockSupplementParts(ctx context.Context, tx sqlx.Session, network string, q *model.ChainReceiveRequest, first, second int64) ([]SupplementPart, error) {
	if first == second || q.MatchedEventId.Valid || q.Purpose != ReceiveMerchantPayment {
		return nil, ErrReceiveMismatch
	}
	var parts []SupplementPart
	err := tx.QueryRowsCtx(ctx, &parts, `SELECT e.*,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route`+CollectionSources+`
 AND e.id IN (?,?) AND c.id IS NULL AND z.event_id IS NULL AND src.id IS NULL AND a.id=? AND x.network=?
 AND e.source_owner=? AND e.asset_id=?
 ORDER BY e.id=? DESC FOR UPDATE`, first, second, q.AddressId, network, q.PayerOwner, q.AssetId, first)
	if err != nil {
		return nil, err
	}
	if len(parts) != 2 || parts[0].Id != first || parts[1].Id != second || !orderedParts(network, parts[0], parts[1]) {
		return nil, ErrReceiveMismatch
	}
	for _, p := range parts {
		if !SupplementEligible(network, p.Route, p.FeePayer, q, p.Signature, p.Slot, p.Evidence, eventFacts(&p.ChainTransferEvent)) {
			return nil, ErrReceiveMismatch
		}
	}
	short, err := MerchantShortfall(q, parts[0].AmountAtoms)
	if err != nil || short != parts[1].AmountAtoms {
		return nil, ErrReceiveMismatch
	}
	return parts, nil
}

// Find must never present the short first payment as the full collection.
func (a *Attribution) confirmedSupplement(ctx context.Context, q *model.ChainReceiveRequest, first *model.ChainTransferEvent, original *model.ChainObservedTransaction, addr *model.ChainReceiveAddress) (*EventKey, error) {
	var id int64
	err := a.conn.QueryRowCtx(ctx, &id, `SELECT second_event_id FROM chain_receipt_supplement WHERE request_id=? AND first_event_id=? AND network=? AND confirmed_at IS NOT NULL`, q.Id, first.Id, addr.Network)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReceiveMismatch
	}
	if err != nil {
		return nil, err
	}
	ev, err := a.events.FindOne(ctx, id)
	if err != nil {
		return nil, err
	}
	tx, err := a.observations.FindOne(ctx, ev.TransactionId)
	if err != nil {
		return nil, err
	}
	short, err := MerchantShortfall(q, first.AmountAtoms)
	if err != nil || ev.AmountAtoms != short || tx.Network != addr.Network || original.Network != tx.Network ||
		!orderedParts(tx.Network, SupplementPart{Signature: original.Signature, Slot: original.Slot, Evidence: original.EvidenceJson}, SupplementPart{Signature: tx.Signature, Slot: tx.Slot, Evidence: tx.EvidenceJson}) ||
		first.RecipientOwner != addr.Owner || ev.RecipientOwner != addr.Owner ||
		!SupplementEligible(tx.Network, addr.Route, original.FeePayer, q, original.Signature, original.Slot, original.EvidenceJson, eventFacts(first)) {
		return nil, ErrReceiveMismatch
	}
	if !SupplementEligible(tx.Network, addr.Route, tx.FeePayer, q, tx.Signature, tx.Slot, tx.EvidenceJson, eventFacts(ev)) {
		ok, err := a.confirmedSponsoredShortfall(ctx, q, first, ev, tx)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrReceiveMismatch
		}
	}
	return &EventKey{Network: tx.Network, Signature: tx.Signature, Kind: ev.EventKind, Index: int(ev.InstructionIndex)}, nil
}
