package backoffice

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/rewardtransfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/shopspring/decimal"
)

const (
	ReviewPending         = "pending"
	ReviewHistory         = "history"
	ReviewReward          = "reward"
	ReviewWithdrawalScope = "withdrawal"
	ReviewFeeDecision     = "fee_decision"
)

type AdminReview struct {
	Reference                              string              `db:"reference"`
	Kind                                   string              `db:"kind"`
	Idx, UserIdx, MerchantIdx, ReviewerIdx string              `db:"-"`
	OrderNo                                string              `db:"order_no"`
	Asset                                  string              `db:"asset"`
	Recipient                              string              `db:"recipient"`
	Amount                                 decimal.Decimal     `db:"amount"`
	Held                                   decimal.NullDecimal `db:"held"`
	State                                  string              `db:"state"`
	SubmittedAt                            time.Time           `db:"submitted_at"`
	Reason                                 string              `db:"reason"`
	Action                                 string              `db:"action"`
	Before                                 string              `db:"previous"`
	After                                  string              `db:"decision"`
	OperatorName                           string              `db:"operator_name"`
	ReviewReason                           string              `db:"review_reason"`
	EventAt                                time.Time           `db:"event_at"`
	TraceID                                string              `db:"trace_id"`
}

type reviewRow struct {
	AdminReview
	ObjectID   int64 `db:"object_id"`
	UserID     int64 `db:"user_id"`
	MerchantID int64 `db:"merchant_id"`
	ReviewerID int64 `db:"reviewer_id"`
}

// The inbox only lists unresolved reviews. Approval, dispatch and confirmation
// of a transfer are separate stages. P01 continues to track execution.
const pendingReviews = `
 SELECT 'reward' kind,id object_id,created_at event_at FROM reward_transfer WHERE status=?
 UNION ALL SELECT 'withdrawal',id,created_at FROM usd_withdrawal WHERE status IN (?,?)
 UNION ALL SELECT 'balance_refund',id,created_at FROM merchant_balance_refund WHERE state IN (?,?)
 UNION ALL SELECT 'sol_refund',id,submitted_at FROM merchant_sol_refund WHERE submitted_at IS NOT NULL AND state IN (?,?)
 UNION ALL SELECT 'base_refund',id,submitted_at FROM merchant_base_refund WHERE submitted_at IS NOT NULL AND state IN (?,?)
 UNION ALL SELECT 'ton_refund',id,submitted_at FROM merchant_ton_refund WHERE submitted_at IS NOT NULL AND state IN (?,?)
 UNION ALL SELECT 'settlement',id,submitted_at FROM merchant_sol_settlement WHERE submitted_at IS NOT NULL AND state IN (?,?)`

// Read decisions from their immutable sources. A single application can have
// multiple approvals or fee decisions. Never infer them from its latest state.
const reviewedApplications = `
 SELECT CASE
   WHEN target_realm=? AND action=? THEN 'reward'
   WHEN target_realm=? AND action IN (?,?) THEN 'withdrawal'
   WHEN target_realm=? AND action=? THEN 'balance_refund'
   WHEN target_realm=? AND action=? THEN 'sol_refund'
   WHEN target_realm=? AND action=? THEN 'base_refund'
   WHEN target_realm=? AND action=? THEN 'ton_refund'
   WHEN target_realm=? AND action IN (?,?,?) THEN 'settlement'
 END kind,target_id object_id,created_at event_at,action,before_value previous,after_value decision,
 IF(actor_realm=?,actor_id,0) reviewer_id,IF(actor_realm=?,actor_realm,'') operator_name,reason review_reason,trace_id,LPAD(id,20,'0') event_key,'' tx_ref
 FROM backoffice_audit WHERE actor_realm IN (?,?) AND result=?`

// Fee decisions are made by the isolated payout tools, outside the admin
// audit table. The attempt key only breaks timestamp ties inside this query.
func reviewEvents(view string) (string, []any) {
	if view == ReviewPending {
		return `SELECT p.*,'' action,'' previous,'' decision,0 reviewer_id,'' operator_name,
            '' review_reason,'' trace_id,'' event_key,'' tx_ref FROM (` + pendingReviews + `) p`, []any{
				rewardtransfer.PendingReview, withdrawal.PendingReview, withdrawal.FailureReview,
				RefundPending, RefundAwaitingFunds, RefundPending, SolRefundFeeReview,
				RefundPending, BaseRefundFeeReview, RefundPending, TONRefundFeeReview,
				SettlementPending, SettlementFeeReview,
			}
	}
	args := []any{RewardTransfer, ActionReviewRewardTransfer, Withdrawal, ActionReviewWithdrawal, ActionSettleWithdrawalFailure,
		RefundRealm, actionReviewRefund, SolRefundRealm, actionReviewSolRefund,
		BaseRefundRealm, actionReviewBaseRefund, TONRefundRealm, actionReviewTONRefund,
		SolSettlementRealm, actionApproveSettlement, actionRejectSettlement, actionRequestSolPayout, Admin, Super, Admin, Super, ResultSuccess}
	parts := []string{reviewedApplications}
	// Look up the transaction for this attempt, not a later retry on the same document.
	const solRef = "(SELECT signature FROM solana_payout WHERE id=a.payout_id)"
	const baseRef = "(SELECT tx_hash FROM base_payout WHERE id=a.payout_id)"
	for _, src := range []struct{ kind, table, owner, key, ref string }{
		{ReconcileSolRefund, "merchant_sol_refund_attempt", "refund_id", "payout_id", solRef},
		{ReconcileBaseRefund, "merchant_base_refund_attempt", "refund_id", "payout_id", baseRef},
		{ReconcileTONRefund, "merchant_ton_refund_attempt", "refund_id", "body_hash", "a.body_hash"},
		{ReconcileSettlement, "merchant_sol_settlement_attempt", "settlement_id", "payout_id", solRef},
		{ReconcileSettlement, "merchant_base_settlement_attempt", "settlement_id", "payout_id", baseRef},
		{ReconcileSettlement, "merchant_nile_settlement_attempt", "settlement_id", "payout_id", "(SELECT tx_id FROM tron_payout WHERE id=a.payout_id)"},
		{ReconcileSettlement, "merchant_ton_settlement_attempt", "settlement_id", "intent_id", "(SELECT body_hash FROM chain_send_intent WHERE id=a.intent_id)"},
	} {
		parts = append(parts, fmt.Sprintf(`SELECT ?,%s,decided_at,?,'',fee_bearer,0,operator_name,decision_reason,'',
          CONCAT('%s/',%s),%s FROM %s a WHERE decided_at IS NOT NULL`, src.owner, src.table, src.key, src.ref, src.table))
		args = append(args, src.kind, ReviewFeeDecision)
	}
	return strings.Join(parts, " UNION ALL "), args
}

// Page the events first, then resolve the original document in the same
// statement. A hold is shown only for a pending case, never as a past snapshot.
const reviewPageSQL = `WITH events AS (%s), visible AS (
 SELECT * FROM events WHERE %s ORDER BY %s LIMIT ? OFFSET ?
)
SELECT v.kind,v.object_id,v.event_at,v.action,v.previous,v.decision,v.reviewer_id,v.operator_name,v.review_reason,v.trace_id,
 CASE WHEN v.action=? OR (v.action='' AND w.status=?) THEN COALESCE(NULLIF(w.ton_receipt_hash,''),w.tx_signature)
      WHEN v.action='' THEN COALESCE(l.payout_signature,b.payout_hash,t.body_hash,s.payout_signature,'')
      ELSE COALESCE(v.tx_ref,'') END reference,
 COALESCE(r.user_id,w.user_id,0) user_id,COALESCE(o.merchant_id,s.merchant_id,0) merchant_id,
 COALESCE(o.order_no,'') order_no,COALESCE(w.asset_id,l.asset_id,b.asset_id,s.asset_id,
    IF(t.id IS NULL,'',IF(t.principal_usdt_atoms>0,?,?))) asset,
 COALESCE(w.recipient,l.recipient,b.recipient,t.recipient,s.recipient,'') recipient,
 COALESCE(r.amount,w.total_usd,o.amount_usd,s.amount_usd) amount,
 CASE WHEN v.action<>'' THEN NULL
      WHEN w.id IS NOT NULL THEN h.amount
      WHEN f.id IS NOT NULL THEN IF(f.state=?,f.amount_usd,0)
      ELSE COALESCE(r.amount,l.balance_usd+l.principal_usd+l.fee_cap_usd+l.funding_cap_usd,
           b.balance_usd+b.principal_usd+b.fee_cap_usd,t.balance_usd+t.principal_usd+t.fee_cap_usd,
           s.amount_usd-s.charged_usd) END held,
 COALESCE(r.status,w.status,f.state,l.state,b.state,t.state,s.state) state,
 COALESCE(r.created_at,w.created_at,f.created_at,l.submitted_at,b.submitted_at,t.submitted_at,s.submitted_at) submitted_at,
 COALESCE(r.risk_reason,w.risk_reason,f.reason,l.reason,b.reason,t.reason,'') reason
 FROM visible v
 LEFT JOIN reward_transfer r ON v.kind='reward' AND r.id=v.object_id
 LEFT JOIN usd_withdrawal w ON v.kind='withdrawal' AND w.id=v.object_id
 LEFT JOIN account_hold h ON h.id=IF(w.status=?,w.failure_fee_hold_id,w.hold_id) AND h.resolved_at IS NULL
 LEFT JOIN merchant_balance_refund f ON v.kind='balance_refund' AND f.id=v.object_id
 LEFT JOIN merchant_sol_refund l ON v.kind='sol_refund' AND l.id=v.object_id
 LEFT JOIN merchant_base_refund b ON v.kind='base_refund' AND b.id=v.object_id
 LEFT JOIN merchant_ton_refund t ON v.kind='ton_refund' AND t.id=v.object_id
 LEFT JOIN merchant_order o ON o.id=COALESCE(f.order_id,l.order_id,b.order_id,t.order_id)
 LEFT JOIN merchant_sol_settlement s ON v.kind='settlement' AND s.id=v.object_id
 ORDER BY %s`

func (s *Service) AdminReviews(ctx context.Context, actor Actor, view, scope string, page int64) ([]AdminReview, bool, error) {
	if actor.Realm != Admin {
		return nil, false, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, actor, true, false); err != nil {
		return nil, false, err
	}
	if (view != ReviewPending && view != ReviewHistory) || page < 1 || page > 1000000 {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	events, args := reviewEvents(view)
	var where string
	switch scope {
	case WorkAll:
		where = "kind IS NOT NULL"
	case WorkRefund:
		where = "kind IN ('balance_refund','sol_refund','base_refund','ton_refund')"
	case ReviewReward, ReviewWithdrawalScope, WorkSettlement:
		where = "kind=?"
		args = append(args, scope)
	default:
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	order := "event_at,kind,object_id"
	if view == ReviewHistory {
		order = "event_at DESC,kind,object_id,event_key DESC"
	}
	query := fmt.Sprintf(reviewPageSQL, events, where, order, order)
	args = append(args, PageSize+1, (page-1)*PageSize, ActionSettleWithdrawalFailure, withdrawal.FailureReview,
		chainassets.TONDepositTestUSDT, chainassets.TONTestnetNative, RefundPending, withdrawal.FailureReview)
	var rows []reviewRow
	if err := s.store.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, false, err
	}
	more := len(rows) > PageSize
	if more {
		rows = rows[:PageSize]
	}
	out := make([]AdminReview, 0, len(rows))
	for _, row := range rows {
		for _, field := range []struct {
			dst   *string
			realm Realm
			id    int64
		}{
			{&row.Idx, workRealms[row.Kind], row.ObjectID}, {&row.UserIdx, Product, row.UserID},
			{&row.MerchantIdx, MerchantProfile, row.MerchantID}, {&row.ReviewerIdx, Admin, row.ReviewerID},
		} {
			idx, err := s.Idx(field.realm, field.id)
			if err != nil {
				return nil, false, err
			}
			*field.dst = idx
		}
		out = append(out, row.AdminReview)
	}
	return out, more, nil
}
