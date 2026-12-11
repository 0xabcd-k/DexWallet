package deposit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	merchant "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/deposit"
	"github.com/0xabcd-k/DexWallet/backend/transaction"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	SolGasCoveredOnChain  = "covered_on_chain"
	SolGasNotExecuted     = "not_executed"
	SolGasBelowCent       = "below_cent"
	SolGasOrdinaryFailure = "ordinary_failure"
	SolGasPlatformFault   = "platform_fault"
)

// Check the displayed USD ceiling without moving money. An indicative quote
// retains the ceiling if there are insufficient available dollars.
func OfferSolGasReserve(ctx context.Context, ledger *account.Service, payer int64, q *chainassets.DepositPreview) error {
	cap, err := q.SolFailureBudget()
	if err != nil {
		return err
	}
	q.SolFailureFeeCapUSD = cap.StringFixed(2)
	return checkFailureReserve(ctx, ledger, payer, q, cap)
}

func checkFailureReserve(ctx context.Context, ledger *account.Service, payer int64, q *chainassets.DepositPreview, cap decimal.Decimal) error {
	if cap.IsZero() {
		return nil
	}
	err := ledger.CheckAvailableUSD(ctx, payer, cap)
	var app *apperror.Error
	if errors.As(err, &app) && app.Code == apperror.InsufficientBalance {
		q.FeeFundingPending = true
		return nil
	}
	return err
}

// The quote, signed order and hold are admitted in the caller's transaction.
// Historical quotes have no grant to debit USD.
func ReserveSolGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, payer, orderID int64, q chainassets.DepositPreview, consent string) error {
	if q.FeeFundingPending || consent != q.SolFailureFeeCapUSD {
		return apperror.New(apperror.Conflict, errors.New("Solana USD fee authorization differs from quote"))
	}
	if consent == "" {
		return nil
	}
	cap, err := q.SolFailureBudget()
	if err != nil || cap.StringFixed(2) != consent {
		return errors.New("invalid Solana USD reserve")
	}
	var hold sql.NullInt64
	if cap.IsPositive() {
		id, err := ledger.Hold(ctx, tx, account.HoldRequest{BusinessType: account.BusinessSolGasFee, BusinessID: orderID, UserID: payer, Amount: cap})
		if err != nil {
			return err
		}
		hold = sql.NullInt64{Int64: id, Valid: true}
	}
	res, err := tx.ExecCtx(ctx, `UPDATE sol_deposit_order o
		JOIN deposit_quote_confirmation q ON q.quote_idx=o.quote_idx
		SET o.failure_fee_cap_usd=?, o.failure_fee_hold_id=?
		WHERE o.id=? AND o.quote_idx=? AND q.user_id=?
		AND o.accepted_at IS NOT NULL AND o.failure_fee_cap_usd IS NULL`, cap.StringFixed(2), hold, orderID, q.QuoteIdx, payer)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("Solana fee reservation conflicts with acceptance")
	}
	return err
}

func acceptedSolGasBudget(o *model.SolDepositOrder, q chainassets.DepositPreview) (decimal.Decimal, error) {
	cap, err := q.SolFailureBudget()
	if err != nil || q.FeeFundingPending || q.MaxGas != q.EstimatedGas ||
		!o.FailureFeeCapUsd.Valid || !o.FailureFeeCapUsd.Decimal.Equal(cap) ||
		cap.StringFixed(2) != q.SolFailureFeeCapUSD || cap.IsPositive() != o.FailureFeeHoldId.Valid ||
		!o.AcceptedAt.Valid || o.QuoteIdx != q.QuoteIdx || o.OrderIdx != q.SolOrderIdx ||
		o.AssetId != q.AssetID || o.MessageSha256 != q.MessageSHA256 {
		return decimal.Zero, errors.New("Solana reserve differs from accepted terms")
	}
	return cap, nil
}

// Requires the locked order and matching immutable quote. An ordinary failed
// execution with a chargeable fee waits for an operator's evidence of cause.
func settleSolGas(ctx context.Context, tx sqlx.Session, ledger *account.Service, o *model.SolDepositOrder, q chainassets.DepositPreview, decision, reason string) error {
	if q.SolFailureFeeCapUSD == "" && !o.FailureFeeCapUsd.Valid {
		if decision != "" {
			return errors.New("historical order has no failure fee consent")
		}
		return nil
	}
	cap, err := acceptedSolGasBudget(o, q)
	if err != nil {
		return err
	}
	if o.FailureFeeOutcome != "" {
		if decision != "" && (decision != o.FailureFeeOutcome || reason != o.FailureFeeReviewReason) {
			return apperror.New(apperror.Conflict, errors.New("different final fee decision"))
		}
		return nil
	}
	outcome := decision
	charged := decimal.Zero
	switch {
	case o.ExecutionState == SolExpiredUnpaid && q.CombinedBalanceUSD != "":
		// The enclosing merchant transaction verified the full finalized window.
		outcome = SolGasNotExecuted
	case o.ExecutionState == SolReview && !o.TxSignature.Valid && o.SponsorPolicy == "" && o.ActualLamportsFee == 0:
		outcome = SolGasNotExecuted
	case o.ExecutionState == SolFinalized || o.ExecutionState == SolFailed:
		actual := decimal.New(o.ActualLamportsFee, -9)
		if !o.TxSignature.Valid || o.FinalizedSlot <= 0 || o.SponsorPolicy != devnetSponsorPolicy || actual.String() != q.MaxGas || q.EstimatedGas != q.MaxGas {
			return errors.New("unverified original Solana fee")
		}
		if o.ExecutionState == SolFinalized {
			outcome = SolGasCoveredOnChain
		} else if o.ActualFundingLamports != 0 {
			return errors.New("unexpected account funding on failed transaction")
		} else if cap.IsZero() {
			outcome = SolGasBelowCent
		} else if decision == "" {
			return nil
		} else if decision == SolGasOrdinaryFailure {
			charged = cap
		}
	default:
		return ErrSolNotFinalized
	}
	if decision != "" && outcome != decision {
		return apperror.New(apperror.Conflict, errors.New("review requires chargeable finalized failure"))
	}
	if o.FailureFeeHoldId.Valid && q.CombinedBalanceUSD != "" && charged.IsZero() {
		if _, err := ledger.Release(ctx, tx, o.FailureFeeHoldId.Int64, am.HoldNotExecuted); err != nil {
			return err
		}
	} else if o.FailureFeeHoldId.Valid {
		var credits []account.Entry
		if charged.IsPositive() {
			credits = []account.Entry{{System: account.SystemUSDClearing, Side: account.SideCredit, Amount: charged}}
		}
		if _, err = ledger.ConsumeWithReturn(ctx, tx, o.FailureFeeHoldId.Int64, credits, cap.Sub(charged)); err != nil {
			return err
		}
	}
	_, err = tx.ExecCtx(ctx, "UPDATE sol_deposit_order SET failure_fee_outcome=?,failure_fee_charged_usd=?,failure_fee_review_reason=?,failure_fee_settled_at=UTC_TIMESTAMP(3) WHERE id=?", outcome, charged.StringFixed(2), reason, o.Id)
	return err
}

// ResolveSolGas is also the keyless recovery entry for an unsigned expiry
// or a finalized failure. It never broadcasts or initiates an extra charge.
func ResolveSolGas(ctx context.Context, runner *transaction.Runner, ledger *account.Service, idx, signature, decision, reason string) error {
	reason = strings.TrimSpace(reason)
	if !idxSyntax.MatchString(idx) || (decision == "" && (reason != "" || signature != "")) ||
		(decision != "" && ((decision != SolGasOrdinaryFailure && decision != SolGasPlatformFault) ||
			signature == "" || reason == "" || utf8.RuneCountInString(reason) > 512)) {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	return runner.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		conn := sqlx.NewSqlConnFromSession(tx)
		o, err := model.NewSolDepositOrderModel(conn).LockByQuoteIdx(ctx, idx)
		if err != nil {
			return err
		}
		if decision != "" && (o.ExecutionState != SolFailed || !o.TxSignature.Valid || o.TxSignature.String != signature) {
			return apperror.New(apperror.Conflict, errors.New("failed original signature required"))
		}
		if o.ExecutionState != SolFailed && !(o.ExecutionState == SolReview && !o.TxSignature.Valid) {
			return ErrSolNotFinalized
		}
		record, err := model.NewDepositQuoteConfirmationModel(conn).FindOne(ctx, idx)
		if err != nil {
			return err
		}
		var q chainassets.DepositPreview
		if err = json.Unmarshal([]byte(record.SnapshotJson), &q); err != nil {
			return err
		}
		if q.CombinedBalanceUSD != "" {
			// The merchant failure transaction releases principal first. A separate
			// operator decision may only resolve the remaining authorized fee.
			var state string
			if err := tx.QueryRowCtx(ctx, &state, "SELECT state FROM merchant_combined_sol_quote WHERE quote_idx=? FOR UPDATE", idx); err != nil {
				return err
			}
			if state != merchant.CombinedSolFailed {
				return apperror.New(apperror.Conflict, errors.New("settle combined payment result before reviewing its fee"))
			}
		}
		return settleSolGas(ctx, tx, ledger, o, q, decision, reason)
	})
}
