package chainreceipt

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const ShortfallApplied = "applied"

func DirectShortfallReceipt(q *model.ChainReceiveRequest, signature string, slot int64, evidence string, ev Event) bool {
	if chainassets.IsBaseWithdrawalAsset(q.AssetId) {
		return SupplementEligible(chainassets.BaseSepolia, SingleUseAddress, q.PayerOwner, q, signature, slot, evidence, ev) && lessAtoms(ev.Atoms, q.AmountAtoms)
	}
	when, ok := directSolTransferTime(q.PayerOwner, signature, slot, evidence, ev)
	return ok && when >= q.OpensAt && when < q.ExpiresAt && atoms(q.AmountAtoms) && lessAtoms(ev.Atoms, q.AmountAtoms)
}

// The caller locks the original request first. Restrict new payments to a
// dedicated address and a single, direct, already finalized first payment.
func LockShortfall(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, first int64) (SupplementPart, error) {
	var p SupplementPart
	_, token := chainassets.SolanaTokenMint(q.AssetId)
	network := chainassets.SolanaDevnet
	if chainassets.IsBaseWithdrawalAsset(q.AssetId) {
		network = chainassets.BaseSepolia
	}
	if q.MatchedEventId.Valid || q.Purpose != ReceiveMerchantPayment || (network == chainassets.SolanaDevnet && !token && q.AssetId != chainassets.SolanaDevnetSOL) || q.PaymentReference != "" {
		return p, ErrReceiveMismatch
	}
	err := tx.QueryRowCtx(ctx, &p, `SELECT e.*,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route`+CollectionSources+`
 AND e.id=? AND a.id=? AND a.route=? AND x.network=? AND c.id IS NULL AND z.event_id IS NULL AND src.id IS NULL
 AND e.source_owner=? AND e.asset_id=? FOR UPDATE`, first, q.AddressId, SingleUseAddress, network, q.PayerOwner, q.AssetId)
	if err != nil {
		return p, err
	}
	if p.FeePayer != q.PayerOwner || !DirectShortfallReceipt(q, p.Signature, p.Slot, p.Evidence, eventFacts(&p.ChainTransferEvent)) {
		return p, ErrReceiveMismatch
	}
	return p, nil
}

// Never ask for new funds if an existing receipt can already close the gap.
// Only the expected platform signature may be excluded during finalization.
func CheckShortfallGap(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, p SupplementPart, exclude string) error {
	due, err := MerchantShortfall(q, p.AmountAtoms)
	if err != nil {
		return err
	}
	var id int64
	err = tx.QueryRowCtx(ctx, &id, `SELECT e.id`+CollectionSources+` AND a.id=? AND e.id<>? AND e.source_owner=? AND e.asset_id=?
 AND e.amount_atoms IN (?,?) AND x.signature<>? AND c.id IS NULL AND z.event_id IS NULL LIMIT 1 FOR UPDATE`,
		q.AddressId, p.Id, q.PayerOwner, q.AssetId, due, q.AmountAtoms, exclude)
	if err == nil {
		return ErrReceiveConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = tx.QueryRowCtx(ctx, &id, "SELECT request_id FROM chain_receipt_supplement WHERE request_id=? FOR UPDATE", q.Id)
	if err == nil {
		return ErrReceiveConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// A sponsored second leg is never admitted to generic receipt matching.
// The executor verified the finalized wire and both signatures. Bind only
// that exact stored event and use its block time, even after a slow recovery.
func SolShortfallDelivery(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, p SupplementPart, signature, sponsor string, slot, fee int64) (int64, bool, error) {
	var part SupplementPart
	err := tx.QueryRowCtx(ctx, &part, `SELECT e.*,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route`+CollectionSources+`
 AND a.id=? AND x.signature=? AND x.network=? AND x.slot=? AND x.fee_atoms=? AND x.fee_payer=?
 AND e.instruction_index=0 AND e.event_kind=? AND e.source_owner=? AND e.asset_id=? AND c.id IS NULL AND z.event_id IS NULL AND src.id IS NULL FOR UPDATE`,
		q.AddressId, signature, chainassets.SolanaDevnet, slot, strconv.FormatInt(fee, 10), sponsor, SolanaInstruction, q.PayerOwner, q.AssetId)
	if err != nil {
		return 0, false, err
	}
	due, err := MerchantShortfall(q, p.AmountAtoms)
	if err != nil || due != part.AmountAtoms {
		return 0, false, ErrReceiveMismatch
	}
	proof, ref, err := combinedMemo([]byte(part.Evidence))
	if err != nil || ref != nil || proof.BlockTime <= 0 {
		return 0, false, ErrReceiveMismatch
	}
	ev := eventFacts(&part.ChainTransferEvent)
	if q.AssetId == chainassets.SolanaDevnetSOL {
		if !proof.nativeCredit(ev) {
			return 0, false, ErrReceiveMismatch
		}
	} else if part.Mint != p.Mint || part.SourceAccount != p.SourceAccount || part.RecipientAccount != p.RecipientAccount || !proof.verifiedTokenMovement(ev, false) {
		return 0, false, ErrReceiveMismatch
	}
	return part.Id, slot > p.Slot && proof.BlockTime >= q.OpensAt && proof.BlockTime < q.ExpiresAt, nil
}

func (a *Attribution) confirmedSponsoredShortfall(ctx context.Context, q *model.ChainReceiveRequest, first, ev *model.ChainTransferEvent, tx *model.ChainObservedTransaction) (bool, error) {
	_, token := chainassets.SolanaTokenMint(q.AssetId)
	if tx.Network == chainassets.BaseSepolia {
		if !chainassets.IsBaseWithdrawalAsset(q.AssetId) || ev.AssetId != q.AssetId || ev.SourceOwner != q.PayerOwner || tx.FeePayer != ev.RecipientOwner || ev.SourceOwner == tx.FeePayer || (q.AssetId == chainassets.BaseSepoliaETH && ev.EventKind != EVMCall) || (q.AssetId != chainassets.BaseSepoliaETH && ev.EventKind != EVMLog) {
			return false, nil
		}
	} else if tx.Network != chainassets.SolanaDevnet || (q.AssetId != chainassets.SolanaDevnetSOL && !token) || ev.AssetId != q.AssetId || ev.SourceOwner != q.PayerOwner || ev.InstructionIndex != 0 || tx.FeePayer == ev.SourceOwner {
		return false, nil
	}
	var ok bool
	err := a.conn.QueryRowCtx(ctx, &ok, `SELECT EXISTS(SELECT 1 FROM chain_receipt_shortfall h JOIN chain_receipt_supplement p
 ON p.request_id=h.request_id AND p.proposal_idx=h.attempt_idx AND p.wallet_signature=h.wallet_signature
 WHERE h.network=? AND p.network=h.network AND h.request_id=? AND h.first_event_id=? AND h.second_event_id=? AND h.tx_signature=? AND h.final_slot=? AND h.state=?)`, tx.Network, q.Id, first.Id, ev.Id, tx.Signature, tx.Slot, ShortfallApplied)
	return ok, err
}
