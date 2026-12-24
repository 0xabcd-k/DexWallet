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

type SolPart struct {
	model.ChainTransferEvent
	Signature string `db:"signature"`
	Slot      int64  `db:"slot"`
	Evidence  string `db:"evidence_json"`
}

// SolSupplementEligible applies the same receipt checks in P06 and under lock.
// A receipt tagged for an independent merchant return cannot also pay this request.
func SolSupplementEligible(q *model.ChainReceiveRequest, signature, evidence string, ev Event) bool {
	if ev.Kind != SolanaInstruction || q.AssetId != ev.AssetID || q.PayerOwner != ev.SourceOwner || !key(signature, 64) || !atoms(ev.Atoms) {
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
// free of reservations. Only direct payments to a single-use address
// are eligible, never an independent merchant-return memo or a sponsored order.
func LockSolParts(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, first, second int64) ([]SolPart, error) {
	if first == second || q.MatchedEventId.Valid || q.Purpose != ReceiveMerchantPayment || q.PaymentReference != "" || !key(q.PayerOwner, 32) || !atoms(q.AmountAtoms) {
		return nil, ErrReceiveMismatch
	}
	var parts []SolPart
	err := tx.QueryRowsCtx(ctx, &parts, `SELECT e.*,x.signature,x.slot,x.evidence_json`+CollectionSources+`
 AND e.id IN (?,?) AND c.id IS NULL AND src.id IS NULL AND a.id=? AND a.route=? AND x.network=?
 AND x.fee_payer=e.source_owner AND e.source_owner=? AND e.asset_id=? AND e.event_kind=?
 ORDER BY x.slot FOR UPDATE`, first, second, q.AddressId, SingleUseAddress, chainassets.SolanaDevnet, q.PayerOwner, q.AssetId, SolanaInstruction)
	if err != nil {
		return nil, err
	}
	if len(parts) != 2 || parts[0].Id != first || parts[1].Id != second || parts[0].Slot >= parts[1].Slot {
		return nil, ErrReceiveMismatch
	}
	for _, p := range parts {
		if !SolSupplementEligible(q, p.Signature, p.Evidence, eventFacts(&p.ChainTransferEvent)) {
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
func (a *Attribution) confirmedSolSupplement(ctx context.Context, q *model.ChainReceiveRequest, first *model.ChainTransferEvent, original *model.ChainObservedTransaction, addr *model.ChainReceiveAddress) (*EventKey, error) {
	var id int64
	err := a.conn.QueryRowCtx(ctx, &id, `SELECT second_event_id FROM chain_sol_supplement WHERE request_id=? AND first_event_id=? AND confirmed_at IS NOT NULL`, q.Id, first.Id)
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
	if err != nil || ev.AmountAtoms != short || tx.Slot <= original.Slot || tx.Network != addr.Network || tx.Network != chainassets.SolanaDevnet || original.Network != tx.Network ||
		first.RecipientOwner != addr.Owner || ev.RecipientOwner != addr.Owner ||
		!SolSupplementEligible(q, original.Signature, original.EvidenceJson, eventFacts(first)) ||
		!SolSupplementEligible(q, tx.Signature, tx.EvidenceJson, eventFacts(ev)) {
		return nil, ErrReceiveMismatch
	}
	return &EventKey{Network: tx.Network, Signature: tx.Signature, Kind: ev.EventKind, Index: int(ev.InstructionIndex)}, nil
}
