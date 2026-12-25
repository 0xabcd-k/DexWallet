package chainreceipt

import (
	"context"
	"encoding/json"

	"github.com/0xabcd-k/DexWallet/backend/internal/solanaspl"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/chainreceipt"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	RefundDuplicate = "duplicate"
	RefundLate      = "late"
)

// SOLUnappliedKind classifies a separate merchant receipt, never the event
// already assigned to the order. A late receipt stays late even if an earlier
// payment is indexed and assigned afterwards.
func SOLUnappliedKind(q *model.ChainReceiveRequest, eventID int64, route, payer, signature string, slot int64, raw string, ev Event) string {
	if q.Purpose != ReceiveMerchantPayment || route != SingleUseAddress || q.PaymentReference != "" ||
		q.AssetId != ev.AssetID || q.PayerOwner != ev.SourceOwner ||
		payer != ev.SourceOwner || q.MatchedEventId.Int64 == eventID || ev.Instruction < 0 || ev.Instruction > 1 || !atoms(ev.Atoms) {
		return ""
	}
	var stored chainassets.SolanaEvidence
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return ""
	}
	proof, ref, err := returnMemoFromTransaction(stored.Transaction)
	if err != nil || ref != nil || proof.BlockTime <= 0 || proof.BlockTime < q.OpensAt ||
		len(proof.Transaction.Message.Instructions) != ev.Instruction+1 {
		return ""
	}
	asset := chainassets.Asset{ID: ev.AssetID, Origin: chainassets.Native, Decimals: 9}
	if ev.AssetID == chainassets.SolanaDevnetSOL {
		if ev.Instruction != 0 || !proof.nativeCredit(ev) {
			return ""
		}
	} else {
		// A standalone transferChecked may only be preceded by idempotent
		// creation of this collector's associated token account.
		mint, ok := chainassets.SolanaTokenMint(ev.AssetID)
		if !ok || ev.Mint != mint || !proof.verifiedTokenMovement(ev, ev.Instruction == 1) {
			return ""
		}
		asset.Contract, asset.Decimals, asset.Origin = mint, solanaspl.Decimals, chainassets.TestFixture
		if ev.AssetID == chainassets.SolanaDevnetUSDC {
			asset.Origin = chainassets.Issuer
		}
	}
	kind := RefundLate
	if proof.BlockTime < q.ExpiresAt {
		if !q.MatchedEventId.Valid || ev.Atoms != q.AmountAtoms {
			return ""
		}
		kind = RefundDuplicate
	}
	req := Request{Network: chainassets.SolanaDevnet, Signature: signature, Instruction: ev.Instruction, AssetID: ev.AssetID, Recipient: ev.RecipientOwner, Atoms: ev.Atoms}
	receipt, err := verify(req, asset, stored)
	if err != nil || receipt.Transaction.Slot != slot || receipt.Transaction.FeePayer != payer || receipt.Event != ev {
		return ""
	}
	return kind
}

// ReserveSOLRefund runs under the request lock. The case and the operator's
// responsibility decision commit together. A retry cannot change the reason.
func ReserveSOLRefund(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, event int64, kind string) error {
	var row struct {
		SupplementPart
		Reserved string `db:"reserved_kind"`
		Request  int64  `db:"reserved_request"`
	}
	err := tx.QueryRowCtx(ctx, &row, `SELECT e.*,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route,
 COALESCE(z.return_kind,'') reserved_kind, COALESCE(z.refund_request_id,0) reserved_request`+CollectionSources+`
 AND e.id=? AND a.id=? AND x.network=? AND c.id IS NULL AND src.id IS NULL
 AND (z.event_id IS NULL OR z.refund_request_id IS NOT NULL) FOR UPDATE`, event, q.AddressId, chainassets.SolanaDevnet)
	if err != nil {
		return err
	}
	if kind == "" || SOLUnappliedKind(q, event, row.Route, row.FeePayer, row.Signature, row.Slot, row.Evidence, eventFacts(&row.ChainTransferEvent)) != kind {
		return ErrReceiveMismatch
	}
	if row.Request != 0 {
		if row.Request != q.Id || row.Reserved != kind {
			return ErrReceiveConflict
		}
		return nil
	}
	_, err = tx.ExecCtx(ctx, `INSERT INTO chain_receipt_surplus(event_id,excess_atoms,refund_request_id,return_kind) VALUES(?,?,?,?)`, event, row.AmountAtoms, q.Id, kind)
	return err
}
