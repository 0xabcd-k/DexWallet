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
	RefundUnderpaid = "underpaid"
)

// UnappliedKind classifies a separate merchant receipt, never the event
// already assigned to the order. A late receipt stays late even if an earlier
// payment is indexed and assigned afterwards.
func UnappliedKind(network string, q *model.ChainReceiveRequest, eventID int64, route, payer, signature string, slot int64, raw string, ev Event) string {
	if q.Purpose != ReceiveMerchantPayment || q.AssetId != ev.AssetID ||
		q.PayerOwner != ev.SourceOwner || q.MatchedEventId.Int64 == eventID {
		return ""
	}
	if network != chainassets.TONTestnet && (route != SingleUseAddress || q.PaymentReference != "" || payer != ev.SourceOwner) {
		return ""
	}
	var when int64
	var ok bool
	switch network {
	case chainassets.TONTestnet:
		// TON receipts may exceed the signed BIGINT used for a refund.
		if _, err := tonNumber(ev.Atoms, 63, true); err != nil {
			return ""
		}
		when, ok = directTONTransferTime(q, route, payer, signature, slot, raw, ev)
	case chainassets.SolanaDevnet:
		when, ok = directSolTransferTime(payer, signature, slot, raw, ev)
	case chainassets.BaseSepolia:
		when, ok = directBaseTransferTime(q, signature, slot, raw, ev)
	}
	if !ok || when < q.OpensAt {
		return ""
	}
	if when >= q.ExpiresAt {
		return RefundLate
	}
	// A different event may settle the order later. This independent
	// receipt keeps its own refund reason and original wallet.
	if _, err := MerchantShortfall(q, ev.Atoms); err == nil {
		return RefundUnderpaid
	}
	if q.MatchedEventId.Valid && ev.Atoms == q.AmountAtoms {
		return RefundDuplicate
	}
	return ""
}

func directSolTransferTime(payer, signature string, slot int64, raw string, ev Event) (int64, bool) {
	if ev.Instruction < 0 || ev.Instruction > 1 || !atoms(ev.Atoms) {
		return 0, false
	}
	var stored chainassets.SolanaEvidence
	if json.Unmarshal([]byte(raw), &stored) != nil {
		return 0, false
	}
	proof, ref, err := returnMemoFromTransaction(stored.Transaction)
	if err != nil || ref != nil || proof.BlockTime <= 0 ||
		len(proof.Transaction.Message.Instructions) != ev.Instruction+1 {
		return 0, false
	}
	asset := chainassets.Asset{ID: ev.AssetID, Origin: chainassets.Native, Decimals: 9}
	if ev.AssetID == chainassets.SolanaDevnetSOL {
		if ev.Instruction != 0 || !proof.nativeCredit(ev) {
			return 0, false
		}
	} else {
		// A standalone transferChecked may only be preceded by idempotent
		// creation of this collector's associated token account.
		mint, ok := chainassets.SolanaTokenMint(ev.AssetID)
		if !ok || ev.Mint != mint || !proof.verifiedTokenMovement(ev, ev.Instruction == 1) {
			return 0, false
		}
		asset.Contract, asset.Decimals, asset.Origin = mint, solanaspl.Decimals, chainassets.TestFixture
		if ev.AssetID == chainassets.SolanaDevnetUSDC {
			asset.Origin = chainassets.Issuer
		}
	}
	req := Request{Network: chainassets.SolanaDevnet, Signature: signature, Instruction: ev.Instruction, AssetID: ev.AssetID, Recipient: ev.RecipientOwner, Atoms: ev.Atoms}
	receipt, err := verify(req, asset, stored)
	if err != nil || receipt.Transaction.Slot != slot || receipt.Transaction.FeePayer != payer || receipt.Event != ev {
		return 0, false
	}
	return proof.BlockTime, true
}

// ReserveUnappliedRefund runs under the request lock. The case and the operator's
// responsibility decision commit together. A retry cannot change the reason.
func ReserveUnappliedRefund(ctx context.Context, tx sqlx.Session, q *model.ChainReceiveRequest, event int64, kind string) error {
	var row struct {
		SupplementPart
		Network  string `db:"network"`
		Reserved string `db:"reserved_kind"`
		Request  int64  `db:"reserved_request"`
	}
	err := tx.QueryRowCtx(ctx, &row, `SELECT e.*,x.network,x.signature,x.slot,x.evidence_json,x.fee_payer,a.route,
 COALESCE(z.return_kind,'') reserved_kind, COALESCE(z.refund_request_id,0) reserved_request`+CollectionSources+`
 AND e.id=? AND a.id=? AND c.id IS NULL AND src.id IS NULL
 AND (z.event_id IS NULL OR z.refund_request_id IS NOT NULL) FOR UPDATE`, event, q.AddressId)
	if err != nil {
		return err
	}
	if kind == "" || UnappliedKind(row.Network, q, event, row.Route, row.FeePayer, row.Signature, row.Slot, row.Evidence, eventFacts(&row.ChainTransferEvent)) != kind {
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
