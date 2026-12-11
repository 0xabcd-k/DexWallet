package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type CombinedSolHistory interface {
	ObserveSolDeposit(context.Context, []byte, chainassets.SolDepositTerms) (chainassets.SolDepositObservation, error)
	ScanCombinedSolExpiry(context.Context, string, string, int64, int64, chainassets.SolExpiryScan) (chainassets.SolExpiryScan, error)
}

// Check one page without a signing key or network access inside a DB transaction.
// Only the submitted wire and its immutable quote may identify the scan. A legacy
// slot supplied by the operator must contain the very same signed blockhash.
func CheckCombinedSolExpiry(ctx context.Context, conn sqlx.SqlConn, runner *transaction.Runner, chain CombinedSolHistory, idx, merchantIdx string, legacySlot int64) (*model.SolDepositOrder, error) {
	if !idxSyntax.MatchString(idx) || merchantIdx == "" || legacySlot < 0 {
		return nil, errors.New("original combined SOL quote and merchant order required")
	}
	rows := model.NewSolDepositOrderModel(conn)
	o, err := rows.FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return nil, err
	}
	record, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
	if err != nil {
		return o, err
	}
	var q chainassets.DepositPreview
	if err = json.Unmarshal([]byte(record.SnapshotJson), &q); err != nil {
		return o, err
	}
	if q.MerchantOrderIdx != merchantIdx || q.QuoteIdx != idx || q.SolOrderIdx != o.OrderIdx || q.AssetID != o.AssetId || q.SolLastValidHeight != o.LastValidHeight ||
		q.SolMessage != o.MessageBase64 || q.MessageSHA256 != o.MessageSha256 || !o.AcceptedAt.Valid || o.SponsorPolicy != devnetSponsorPolicy || !o.TxSignature.Valid {
		return o, errors.New("signed SOL order differs from original payment")
	}
	wire, hash, err := q.CombinedSolExpiryWire(o.UserSignature, o.TxSignature.String)
	if err != nil {
		return o, err
	}
	switch o.ExecutionState {
	case SolExpiredUnpaid, SolFailed, SolFinalized:
		return o, nil
	case SolSigned, SolSubmitted, SolReview:
	default:
		return o, errors.New("original SOL payment has no outstanding signed execution")
	}
	payment, err := q.MerchantSolPayment()
	if err != nil {
		return o, err
	}
	obs, err := chain.ObserveSolDeposit(ctx, wire, payment.Terms)
	if err != nil {
		return o, err
	}
	if obs.Finalized {
		state := SolFinalized
		if obs.Failed {
			state = SolFailed
		}
		if err = rows.AdvanceExecution(ctx, o, state, o.TxSignature, o.SponsorPolicy, obs.Fee, obs.Slot, obs.Funding); err != nil {
			return o, err
		}
		return rows.FindOneByQuoteIdx(ctx, idx)
	}
	if obs.Seen {
		return o, errors.New("original signature seen; awaiting verified final receipt")
	}

	attempt, err := merchant.NewMerchantCombinedSolQuoteModel(conn).FindOneByQuoteIdx(ctx, idx)
	if err != nil {
		return o, err
	}
	if attempt.State != merchant.CombinedSolAccepted {
		return o, errors.New("combined checkout no longer holds this payment attempt")
	}
	var prior chainassets.SolExpiryScan
	if attempt.ExpiryScanJson.Valid {
		if err = json.Unmarshal([]byte(attempt.ExpiryScanJson.String), &prior); err != nil {
			return o, err
		}
	}
	slot := q.SolBlockhashSlot
	if slot == 0 {
		slot = prior.StartSlot
	}
	if slot == 0 {
		slot = legacySlot
	}
	if slot <= 0 || (legacySlot != 0 && slot != legacySlot) {
		return o, errors.New("original blockhash slot required; supply -blockhash-slot for a legacy order")
	}
	next, err := chain.ScanCombinedSolExpiry(ctx, o.TxSignature.String, hash, slot, o.LastValidHeight, prior)
	if err != nil {
		return o, err
	}
	if !next.Matches(o.TxSignature.String, hash, slot, o.LastValidHeight) {
		return o, errors.New("unexpected finalized history checkpoint")
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return o, err
	}
	err = runner.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		locked, err := model.NewSolDepositOrderModel(sqlx.NewSqlConnFromSession(tx)).LockByQuoteIdx(ctx, idx)
		if err != nil {
			return err
		}
		if locked.ExecutionState != o.ExecutionState || locked.TxSignature != o.TxSignature {
			return nil
		}
		r, err := tx.ExecCtx(ctx, `UPDATE merchant_combined_sol_quote SET expiry_scan_json=?
			WHERE quote_idx=? AND state=? AND expiry_scan_json <=> ?`, string(raw), idx, merchant.CombinedSolAccepted, attempt.ExpiryScanJson)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		} // Another reader advanced this page or settled the attempt.
		if next.Complete() {
			if err = checkNoObservedSol(ctx, tx, o.TxSignature.String); err != nil {
				return err
			}
			_, err = tx.ExecCtx(ctx, "UPDATE sol_deposit_order SET execution_state=? WHERE id=?", SolExpiredUnpaid, o.Id)
		}
		return err
	})
	if err != nil {
		return o, err
	}
	return rows.FindOneByQuoteIdx(ctx, idx)
}

// Conflicting evidence from the local receipt listener keeps the funds reserved.
func checkNoObservedSol(ctx context.Context, tx sqlx.Session, signature string) error {
	var slot int64
	err := tx.QueryRowCtx(ctx, &slot, "SELECT slot FROM chain_observed_transaction WHERE network=? AND signature=? FOR UPDATE", chainassets.SolanaDevnet, signature)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("Devnet expiry evidence conflicts with locally observed signature %s at slot %d", signature, slot)
}

func checkCombinedSolExpiryProof(r merchant.MerchantCombinedSolQuote, q chainassets.DepositPreview, o *model.SolDepositOrder) error {
	if !r.ExpiryScanJson.Valid || !o.TxSignature.Valid || o.SponsorPolicy != devnetSponsorPolicy || o.ActualLamportsFee != 0 || o.ActualFundingLamports != 0 || o.FinalizedSlot != 0 {
		return errors.New("expired SOL order has no valid zero-cost proof")
	}
	_, hash, err := q.CombinedSolExpiryWire(o.UserSignature, o.TxSignature.String)
	if err != nil {
		return err
	}
	var proof chainassets.SolExpiryScan
	if err = json.Unmarshal([]byte(r.ExpiryScanJson.String), &proof); err != nil {
		return err
	}
	if (q.SolBlockhashSlot > 0 && q.SolBlockhashSlot != proof.StartSlot) || o.LastValidHeight != q.SolLastValidHeight ||
		!proof.Matches(o.TxSignature.String, hash, proof.StartSlot, o.LastValidHeight) || !proof.Complete() {
		return fmt.Errorf("incomplete verified execution window for SOL quote %s", o.QuoteIdx)
	}
	return nil
}
