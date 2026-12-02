package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const BaseGasDeposit = "deposit"
const baseGasBelowCent = "below_cent"

func OfferBaseGasReserve(ctx context.Context, ledger *account.Service, payer int64, q *chainassets.DepositPreview) error {
	cap, err := q.BaseDepositFailureBudget()
	if err != nil {
		return err
	}
	q.BaseFailureFeeCapUSD = cap.StringFixed(2)
	return checkFailureReserve(ctx, ledger, payer, q, cap)
}

func ReserveBaseDepositGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, payer, id int64, q chainassets.DepositPreview) error {
	cap, err := q.BaseDepositFailureBudget()
	if err != nil || q.FeeFundingPending || q.MaxGas != q.EstimatedGas || q.BaseFailureFeeCapUSD != cap.StringFixed(2) {
		return errors.New("invalid Base deposit reserve")
	}
	var hold sql.NullInt64
	if cap.IsPositive() {
		h, err := ledger.Hold(ctx, tx, account.HoldRequest{BusinessType: account.BusinessBaseDepositGasFee, BusinessID: id, UserID: payer, Amount: cap})
		if err != nil {
			return err
		}
		hold = sql.NullInt64{Int64: h, Valid: true}
	}
	res, err := tx.ExecCtx(ctx, `UPDATE base_deposit_order o JOIN deposit_quote_confirmation q USING(quote_idx)
		SET o.failure_fee_cap_usd=?,o.failure_fee_hold_id=? WHERE o.id=? AND q.user_id=? AND o.quote_idx=? AND o.failure_fee_cap_usd IS NULL`, cap.StringFixed(2), hold, id, payer, q.QuoteIdx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("Base deposit reserve differs from acceptance")
	}
	return err
}

func acceptedBaseDepositReserve(o *model.BaseDepositOrder, q chainassets.DepositPreview) (decimal.Decimal, error) {
	cap, err := q.BaseDepositFailureBudget()
	if err != nil || q.FeeFundingPending || q.MaxGas != q.EstimatedGas || q.BaseFailureFeeCapUSD != cap.StringFixed(2) ||
		o.AssetId != q.AssetID || o.QuoteIdx != q.QuoteIdx || !o.FailureFeeCapUsd.Valid || !cap.Equal(o.FailureFeeCapUsd.Decimal) || cap.IsPositive() != o.FailureFeeHoldId.Valid {
		return decimal.Zero, errors.New("Base deposit reserve differs from original quote")
	}
	return cap, nil
}

// The caller owns the order row lock. A chargeable revert waits for its
// cause. A cost below one cent releases even a positive original reserve.
func (s *BaseExecution) settleDepositGas(ctx context.Context, tx sqlx.Session, o *model.BaseDepositOrder, q chainassets.DepositPreview, outcome, fee, reason string) error {
	if !o.FailureFeeCapUsd.Valid && q.BaseFailureFeeCapUSD == "" {
		return nil
	}
	cap, err := acceptedBaseDepositReserve(o, q)
	if err != nil {
		return err
	}
	if o.FailureFeeOutcome != "" {
		if outcome != "" && (outcome != o.FailureFeeOutcome || reason != o.FailureFeeReviewReason) {
			return errors.New("different final Base deposit fee decision")
		}
		return nil
	}
	charge := decimal.Zero
	if outcome == "" || outcome == baseGasOrdinaryFailure || outcome == BaseGasPlatformFault {
		wei, err := decimal.NewFromString(fee)
		if err != nil || !wei.IsInteger() || wei.IsNegative() || wei.BigInt().BitLen() > 256 {
			return errors.New("invalid finalized Base deposit fee")
		}
		rate, err := decimal.NewFromString(q.GasUSDPerCoin)
		if err != nil {
			return err
		}
		actual := decimal.Min(cap, wei.Shift(-18).Mul(rate).Truncate(2))
		if outcome == "" {
			if actual.IsPositive() {
				return nil
			}
			outcome = baseGasBelowCent
		} else if outcome == baseGasOrdinaryFailure {
			charge = actual
		}
	}
	if o.FailureFeeHoldId.Valid {
		var credits []account.Entry
		if charge.IsPositive() {
			credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charge}}
		}
		if _, err = s.ledger.ConsumeWithReturn(ctx, tx, o.FailureFeeHoldId.Int64, credits, cap.Sub(charge)); err != nil {
			return err
		}
	}
	_, err = tx.ExecCtx(ctx, "UPDATE base_deposit_order SET failure_fee_outcome=?,failure_fee_charged_usd=?,failure_fee_review_reason=?,failure_fee_settled_at=UTC_TIMESTAMP(3) WHERE id=?", outcome, charge.StringFixed(2), reason, o.Id)
	return err
}

// The durable broadcast marker is set immediately before submitting the wire.
// Losing the RPC reply keeps the fee reserve attached to that exact transaction.
func (s *BaseExecution) markDepositBroadcast(ctx context.Context, o *model.BaseDepositOrder) error {
	res, err := s.conn.ExecCtx(ctx, `UPDATE base_deposit_order SET fee_broadcast_at=UTC_TIMESTAMP(3) WHERE id=? AND tx_hash=?
		AND state=? AND failure_fee_cap_usd IS NOT NULL AND failure_fee_outcome='' AND fee_broadcast_at IS NULL`, o.Id, o.TxHash.String, BaseSigned)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 1 {
		return err
	}
	var active bool
	err = s.conn.QueryRowCtx(ctx, &active, "SELECT EXISTS(SELECT 1 FROM base_deposit_order WHERE id=? AND tx_hash=? AND state=? AND failure_fee_outcome='' AND fee_broadcast_at IS NOT NULL)", o.Id, o.TxHash.String, BaseSigned)
	if err == nil && !active {
		return errors.New("Base deposit broadcast closed")
	}
	return err
}

func (s *BaseExecution) stopDepositBeforeSend(ctx context.Context, o *model.BaseDepositOrder, q chainassets.DepositPreview) error {
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var row model.BaseDepositOrder
		if err := tx.QueryRowCtx(ctx, &row, "SELECT * FROM base_deposit_order WHERE id=? FOR UPDATE", o.Id); err != nil {
			return err
		}
		if row.TxHash != o.TxHash || row.State != Accepted && row.State != BaseSigned && row.State != BaseReview {
			return nil
		}
		if row.FeeBroadcastAt.Valid {
			_, err := tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=? WHERE id=?", BaseReview, row.Id)
			return err
		}
		if err := s.settleDepositGas(ctx, tx, &row, q, baseGasUnsent, "", ""); err != nil {
			return err
		}
		_, err := tx.ExecCtx(ctx, "UPDATE base_deposit_order SET state=?,sponsor_nonce=NULL,actual_fee_wei='0' WHERE id=?", BaseFailed, row.Id)
		return err
	})
}

func (s *BaseExecution) ResolveDepositGas(ctx context.Context, idx, hash, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !idxSyntax.MatchString(idx) || len(hash) != 66 || reason == "" || utf8.RuneCountInString(reason) > 512 || (decision != BaseGasOrdinary && decision != BaseGasPlatformFault) {
		return errors.New("original quote, final hash, decision and evidence required")
	}
	if decision == BaseGasOrdinary {
		decision = baseGasOrdinaryFailure
	}
	return s.db.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		var o model.BaseDepositOrder
		if err := tx.QueryRowCtx(ctx, &o, "SELECT * FROM base_deposit_order WHERE quote_idx=? FOR UPDATE", idx); err != nil {
			return err
		}
		if !o.FailureFeeCapUsd.Valid || o.State != BaseFailed || !o.TxHash.Valid || o.TxHash.String != hash || o.FinalizedHeight <= 0 {
			return errors.New("authorized finalized original deposit failure required")
		}
		var raw string
		if err := tx.QueryRowCtx(ctx, &raw, "SELECT snapshot_json FROM deposit_quote_confirmation WHERE quote_idx=?", idx); err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err := json.Unmarshal([]byte(raw), &q); err != nil {
			return err
		}
		return s.settleDepositGas(ctx, tx, &o, q, decision, o.ActualFeeWei, reason)
	})
}
