package deposit

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainreceipt"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	tonGasSuccess         = "covered_on_chain"
	tonGasUnsent          = "not_executed"
	tonGasBelowCent       = "below_cent"
	TonGasOrdinaryFailure = "ordinary_failure"
	TonGasPlatformFault   = "platform_fault"
	tonShortfallReason    = "Finalized platform wallet balance could not cover the signed relay attachment."
)

func OfferTONReserve(ctx context.Context, ledger *account.Service, payer int64, q *chainassets.DepositPreview) error {
	cap, err := q.TONFailureBudget()
	if err != nil {
		return err
	}
	q.FeeFundingPending = false
	return checkFailureReserve(ctx, ledger, payer, q, cap)
}

// Order insertion and the payer's hold share the actor-locked acceptance transaction.
func ReserveTONDepositGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, payer, orderID int64, q chainassets.DepositPreview) error {
	cap, err := q.TONFailureBudget()
	if err != nil || q.FeeFundingPending || q.MaxGas != q.EstimatedGas {
		return errors.New("invalid TON deposit reserve")
	}
	var hold sql.NullInt64
	if cap.IsPositive() {
		id, err := ledger.Hold(ctx, tx, account.HoldRequest{BusinessType: account.BusinessTONDepositGasFee, BusinessID: orderID, UserID: payer, Amount: cap})
		if err != nil {
			return err
		}
		hold = sql.NullInt64{Int64: id, Valid: true}
	}
	res, err := tx.ExecCtx(ctx, `UPDATE ton_deposit_order o JOIN deposit_quote_confirmation c USING(quote_idx)
		SET o.failure_fee_cap_usd=?,o.failure_fee_hold_id=? WHERE o.id=? AND o.quote_idx=? AND c.user_id=? AND o.failure_fee_cap_usd IS NULL`, cap.StringFixed(2), hold, orderID, q.QuoteIdx, payer)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("TON deposit reserve differs from acceptance")
	}
	return err
}

func acceptedTONReserve(o *model.TonDepositOrder, q chainassets.DepositPreview) (decimal.Decimal, error) {
	cap, err := q.TONFailureBudget()
	if err != nil || q.FeeFundingPending || q.MaxGas != q.EstimatedGas || o.QuoteIdx != q.QuoteIdx ||
		!o.FailureFeeCapUsd.Valid || !cap.Equal(o.FailureFeeCapUsd.Decimal) || cap.IsPositive() != o.FailureFeeHoldId.Valid {
		return decimal.Zero, errors.New("TON reserve differs from original authorization")
	}
	return cap, nil
}

// Older receipts recorded the fee but did not retain the platform's ability
// to fund the send. Re-read the original dispatch while the grant is unsettled.
func needsTONShortfallProof(o *model.TonDepositOrder) bool {
	return o.ExecutionFailed == 1 && o.ActualFeeNano.Valid && o.FailureFeeCapUsd.Valid && o.FailureFeeOutcome == "" && !o.FailurePlatformShortfall.Valid
}

func (s *TonExecution) recordTONSkippedDispatch(ctx context.Context, o *model.TonDepositOrder, q chainassets.DepositPreview, proof *chainreceipt.TONDepositDispatchNotSent) error {
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var row model.TonDepositOrder
		if err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM ton_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.DispatchHash != o.DispatchHash || row.ReceiveHash.Valid || (row.State != TonSigned && row.State != TonReview && row.State != TonFailed) {
			return errors.New("skipped TON dispatch conflicts with order")
		}
		if row.ActualFeeNano.Valid && (row.ActualFeeNano.Int64 != proof.FeeNano || !row.PlatformStorageNano.Valid || row.PlatformStorageNano.Int64 != proof.PlatformStorageNano) {
			return errors.New("skipped TON dispatch differs from recorded costs")
		}
		if row.FailurePlatformShortfall.Valid && (row.FailurePlatformShortfall.Int64 != 0) != proof.PlatformShortfall {
			return errors.New("skipped TON dispatch conflicts with recorded platform balance")
		}
		if row.FailureFeeOutcome != "" || row.FailurePlatformShortfall.Valid {
			return nil
		}
		state := TonReview
		if row.State == TonFailed {
			state = TonFailed
		}
		_, err := tx.ExecCtx(ctx, "UPDATE ton_deposit_order SET state=?,execution_failed=1,actual_fee_nano=?,platform_storage_nano=?,failure_platform_shortfall=? WHERE id=?", state, proof.FeeNano, proof.PlatformStorageNano, proof.PlatformShortfall, row.Id)
		if err != nil || state != TonFailed || !proof.PlatformShortfall {
			return err
		}
		// This legacy row already has its final payer non-use checkpoint.
		return s.settleGas(ctx, tx, &row, q, TonGasPlatformFault, tonShortfallReason)
	})
}

// The caller holds the order row lock. A final non-delivery with an unknown
// cause keeps the grant pending when there are chargeable cents.
func (s *TonExecution) settleGas(ctx context.Context, tx sqlx.Session, o *model.TonDepositOrder, q chainassets.DepositPreview, outcome, reason string) error {
	if !o.FailureFeeCapUsd.Valid && q.TONFailureFeeCapUSD == "" {
		return nil
	}
	cap, err := acceptedTONReserve(o, q)
	if err != nil {
		return err
	}
	if o.FailureFeeOutcome != "" {
		if outcome != "" && (outcome != o.FailureFeeOutcome || reason != o.FailureFeeReviewReason) {
			return errors.New("different TON fee decision already recorded")
		}
		return nil
	}
	charge := decimal.Zero
	switch outcome {
	case tonGasSuccess, tonGasUnsent:
	case "", TonGasOrdinaryFailure, TonGasPlatformFault:
		if o.State != TonFailed || o.ExecutionFailed != 1 || o.ReceiveHash.Valid || !o.FailureAuditSeqno.Valid || !o.FailureAuditShard.Valid ||
			!o.ActualFeeNano.Valid || !o.PlatformStorageNano.Valid || o.PlatformStorageNano.Int64 < 0 || o.ActualFeeNano.Int64 < o.PlatformStorageNano.Int64 {
			return errors.New("verified original non-delivery and platform fee required")
		}
		if outcome == TonGasOrdinaryFailure && (!o.FailurePlatformShortfall.Valid || o.FailurePlatformShortfall.Int64 != 0) {
			return errors.New("cannot charge payer for an unverified or underfunded platform relay")
		}
		if outcome == "" && o.FailurePlatformShortfall.Int64 == 1 {
			outcome, reason = TonGasPlatformFault, tonShortfallReason
		}
		rate, _ := decimal.NewFromString(q.GasUSDPerCoin) // Validated by acceptedTONReserve.
		actual := decimal.Min(cap, decimal.New(o.ActualFeeNano.Int64-o.PlatformStorageNano.Int64, -9).Mul(rate).Truncate(2))
		if outcome == "" {
			if actual.IsPositive() {
				return nil
			}
			outcome = tonGasBelowCent
		} else if outcome == TonGasOrdinaryFailure {
			charge = actual
		}
	default:
		return errors.New("invalid TON fee outcome")
	}
	if o.FailureFeeHoldId.Valid {
		var entries []account.Entry
		if charge.IsPositive() {
			entries = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charge}}
		}
		if _, err = s.ledger.ConsumeWithReturn(ctx, tx, o.FailureFeeHoldId.Int64, entries, cap.Sub(charge)); err != nil {
			return err
		}
	}
	_, err = tx.ExecCtx(ctx, "UPDATE ton_deposit_order SET failure_fee_outcome=?,failure_fee_charged_usd=?,failure_fee_review_reason=?,failure_fee_settled_at=UTC_TIMESTAMP(3) WHERE id=?", outcome, charge.StringFixed(2), reason, o.Id)
	return err
}

// The row lock serializes expiry/refund with the last database write before
// handing the original signed bytes to the RPC.
func (s *TonExecution) stopTONBeforeSend(ctx context.Context, o *model.TonDepositOrder, q chainassets.DepositPreview) error {
	release := true
	if q.MerchantOrderIdx != "" && !o.FeeBroadcastAt.Valid {
		// A W5 internal signature can also reach the payer through another relay.
		// Exclusivity ends only after the payer's finalized history proves non-use.
		release = false
		if time.Now().Unix() >= int64(q.TON.ValidUntil) {
			audit, err := s.chain.AuditTONDepositAuthorization(ctx, q, o.UserSignature, o.OrderSignature)
			if err != nil {
				return err
			}
			root, err := base64.StdEncoding.DecodeString(audit.ShardRoot)
			release = audit.Complete && audit.AuthHash == o.AuthHash && audit.Status == chainassets.TONAuthorizationUnused && len(audit.Matches) == 0 && audit.MasterSeqno > 0 && audit.ShardTime >= q.TON.ValidUntil && err == nil && len(root) == 32
		}
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var row model.TonDepositOrder
		if err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM ton_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.DispatchHash != o.DispatchHash || row.ReceiveHash.Valid || row.ExecutionFailed != 0 || row.State == TonCredited || row.State == TonFailed {
			return nil
		}
		if !row.FeeBroadcastAt.Valid && release {
			if err := s.releaseMerchantTONOrder(ctx, tx, q); err != nil {
				return err
			}
			if err := s.settleGas(ctx, tx, &row, q, tonGasUnsent, ""); err != nil {
				return err
			}
		}
		_, err := tx.ExecCtx(ctx, "UPDATE ton_deposit_order SET state=? WHERE id=?", TonReview, row.Id)
		return err
	})
}

func (s *TonExecution) markTONBroadcast(ctx context.Context, o *model.TonDepositOrder) error {
	res, err := s.conn.ExecCtx(ctx, `UPDATE ton_deposit_order SET fee_broadcast_at=UTC_TIMESTAMP(3) WHERE id=? AND dispatch_hash=? AND state=? AND failure_fee_cap_usd IS NOT NULL AND failure_fee_outcome='' AND fee_broadcast_at IS NULL`, o.Id, o.DispatchHash.String, TonSigned)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 1 {
		return err
	}
	var active bool
	err = s.conn.QueryRowCtx(ctx, &active, "SELECT EXISTS(SELECT 1 FROM ton_deposit_order WHERE id=? AND dispatch_hash=? AND state=? AND failure_fee_outcome='' AND fee_broadcast_at IS NOT NULL)", o.Id, o.DispatchHash.String, TonSigned)
	if err == nil && !active {
		return errors.New("TON deposit broadcast closed")
	}
	return err
}

func (s *TonExecution) checkTONNonDelivery(ctx context.Context, o *model.TonDepositOrder, q chainassets.DepositPreview) error {
	audit, err := s.chain.AuditTONDepositAuthorization(ctx, q, o.UserSignature, o.OrderSignature)
	if err != nil {
		return err
	}
	if audit.AuthHash != o.AuthHash {
		return errors.New("TON audit differs from original payer authorization")
	}
	if !audit.Complete || audit.Status != chainassets.TONAuthorizationUnused || len(audit.Matches) != 0 {
		return nil
	}
	root, err := base64.StdEncoding.DecodeString(audit.ShardRoot)
	if err != nil || len(root) != 32 || audit.MasterSeqno <= 0 || audit.ShardTime < q.TON.ValidUntil {
		return errors.New("incomplete TON authorization expiry checkpoint")
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var row model.TonDepositOrder
		if err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM ton_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.State == TonFailed {
			return nil
		}
		if row.State != TonReview || row.DispatchHash != o.DispatchHash || row.AuthHash != audit.AuthHash || row.ExecutionFailed != 1 || row.ReceiveHash.Valid {
			return errors.New("TON audit conflicts with order")
		}
		_, err := tx.ExecCtx(ctx, "UPDATE ton_deposit_order SET state=?,failure_audit_seqno=?,failure_audit_shard=? WHERE id=?", TonFailed, audit.MasterSeqno, audit.ShardRoot, row.Id)
		if err != nil {
			return err
		}
		if err = s.releaseMerchantTONOrder(ctx, tx, q); err != nil {
			return err
		}
		row.State = TonFailed
		row.FailureAuditSeqno = sql.NullInt64{Int64: audit.MasterSeqno, Valid: true}
		row.FailureAuditShard = sql.NullString{String: audit.ShardRoot, Valid: true}
		return s.settleGas(ctx, tx, &row, q, "", "")
	})
}

func (s *TonExecution) ResolveDepositGas(ctx context.Context, idx, hash, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !idxSyntax.MatchString(idx) || len(hash) != 64 || reason == "" || utf8.RuneCountInString(reason) > 512 || (decision != TonGasOrdinaryFailure && decision != TonGasPlatformFault) {
		return errors.New("original quote, dispatch, final cause and evidence required")
	}
	if decision == TonGasOrdinaryFailure {
		row, err := model.NewTonDepositOrderModel(s.conn).FindOneByQuoteIdx(ctx, idx)
		if err != nil {
			return err
		}
		if row.State == TonFailed && row.DispatchHash.String == hash && needsTONShortfallProof(row) {
			// Fetch historical chain evidence outside the settlement transaction.
			if _, err := s.Step(ctx, idx, TonBudget{}, nil); err != nil {
				return err
			}
		}
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var o model.TonDepositOrder
		if err := tx.QueryRowCtx(ctx, &o, "SELECT * FROM ton_deposit_order WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		if !o.FailureFeeCapUsd.Valid || o.State != TonFailed || !o.DispatchHash.Valid || o.DispatchHash.String != hash {
			return errors.New("authorized finalized TON failure required")
		}
		var raw string
		if err := tx.QueryRowCtx(ctx, &raw, "SELECT snapshot_json FROM deposit_quote_confirmation WHERE quote_idx=?", idx); err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal([]byte(raw), &q); err != nil {
			return err
		}
		return s.settleGas(ctx, tx, &o, q, decision, reason)
	})
}
