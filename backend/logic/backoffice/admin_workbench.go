package backoffice

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/deposit"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
	"github.com/0xabcd-k/DexWallet/backend/logic/rewardtransfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"
	"github.com/shopspring/decimal"
)

const (
	WorkAll          = "all"
	WorkReview       = "review"
	WorkPayment      = "payment"
	WorkRefund       = "refund"
	WorkSettlement   = "settlement"
	WorkDelivery     = "delivery"
	WorkOldest       = "oldest"
	WorkNewest       = "newest"
	WorkOverdue      = "overdue"
	WorkCreditReview = "credit_review"
	WorkReturning    = "returning"
)

var workRealms = map[string]Realm{
	"application": MerchantProfile, "address": MerchantProfile, "reward": RewardTransfer, "withdrawal": Withdrawal,
	"balance_refund": RefundRealm, "sol_refund": SolRefundRealm, "base_refund": BaseRefundRealm, "ton_refund": TONRefundRealm,
	"settlement": SolSettlementRealm, "payment": OrderRealm, "receipt": OrderRealm, "delivery": DeliveryRealm,
}

type WorkbenchTotals struct {
	AsOf       time.Time `db:"as_of"`
	Review     int64     `db:"reviews"`
	Payment    int64     `db:"payments"`
	Refund     int64     `db:"refunds"`
	Settlement int64     `db:"settlements"`
	Delivery   int64     `db:"deliveries"`
}

type WorkbenchItem struct {
	QuoteIdx                            string              `db:"work_quote_idx"`
	EventIdx                            string              `db:"-"`
	ReviewOwner                         string              `db:"review_owner"`
	ReviewDueAt                         sql.NullTime        `db:"review_due_at"`
	Kind                                string              `db:"kind"`
	State                               string              `db:"stage"`
	Version                             int64               `db:"version"`
	Since                               sql.NullTime        `db:"since_at"`
	OrderNo                             string              `db:"order_no"`
	Amount                              decimal.NullDecimal `db:"amount_usd"`
	Asset                               string              `db:"asset_id"`
	Reference                           string              `db:"reference"`
	Reason                              string              `db:"reason"`
	Attempts                            int64               `db:"attempts"`
	HTTPStatus                          int64               `db:"http_status"`
	Idx, MerchantIdx, UserIdx, Quantity string              `db:"-"`
}

type workRow struct {
	WorkbenchTotals
	WorkbenchItem
	EventID  int64  `db:"event_id"`
	Object   int64  `db:"object_id"`
	Merchant int64  `db:"merchant_id"`
	User     int64  `db:"user_id"`
	Atoms    string `db:"atoms"`
	Decimals int32  `db:"places"`
}

const pendingReceipts = `
    SELECT q.order_id,q.payer_id,r.event_id,q.quote_idx,r.eligibility AS stage,r.review_reason AS reason
      FROM merchant_combined_sol_return r JOIN merchant_combined_sol_quote q ON q.id=r.attempt_id WHERE r.returned_at IS NULL
    UNION ALL
    SELECT q.order_id,q.payer_id,r.event_id,q.quote_idx,r.eligibility,r.review_reason
      FROM merchant_combined_base_return r JOIN merchant_combined_base_quote q ON q.id=r.attempt_id WHERE r.returned_at IS NULL
    UNION ALL
    SELECT q.order_id,q.payer_id,q.return_event_id,q.quote_idx,COALESCE(NULLIF(c.failure_state,''),?),q.return_reason
      FROM merchant_ton_fee_quote q LEFT JOIN merchant_ton_change c ON c.quote_idx=q.quote_idx
      WHERE q.return_event_id IS NOT NULL AND c.receive_hash IS NULL`

// Read counts and rows from the same snapshot. Each receipt is identified by
// its observed event, even when multiple transfers refer to the same order.
var workbenchSQL = `WITH receipts AS (` + pendingReceipts + `), work (scope,kind,object_id,merchant_id,user_id,version,stage,since_at,order_id,amount_usd,asset_id,reason,reference,event_id) AS (
    SELECT 'review','application',p.id,p.id,0,p.revision,p.state,a.submitted_at,NULL,NULL,NULL,NULL,NULL,NULL
      FROM merchant_profile p JOIN merchant_application a ON a.merchant_id=p.id AND a.revision=p.revision WHERE p.state=?
    UNION ALL
    SELECT 'review','address',a.merchant_id,a.merchant_id,0,a.version,a.state,
      (SELECT MAX(b.created_at) FROM backoffice_audit b WHERE b.target_realm=? AND b.target_id=a.merchant_id
         AND b.action=? AND b.result=? AND b.after_value=CONCAT(a.state,' v',a.version)),
      NULL,NULL,a.asset_id,NULL,NULL,NULL FROM merchant_settlement_address a WHERE a.state=?
    UNION ALL
    SELECT 'review','reward',id,0,user_id,0,status,created_at,NULL,amount,NULL,risk_reason,NULL,NULL
      FROM reward_transfer WHERE status=?
    UNION ALL
    SELECT 'review','withdrawal',id,0,user_id,0,status,created_at,NULL,total_usd,asset_id,risk_reason,tx_signature,NULL
      FROM usd_withdrawal WHERE status IN (?,?)
    UNION ALL
    SELECT 'payment','payment',o.id,o.merchant_id,COALESCE(o.sol_payer_id,b.payer_id,bq.payer_id,t.payer_id),0,
      CASE WHEN s.execution_state=? AND s.credit_voucher_id IS NULL THEN ?
           WHEN o.expires_at<=UTC_TIMESTAMP(3) THEN ? ELSE o.state END,
      COALESCE(o.sol_accepted_at,b.accepted_at,bq.reserved_at,t.accepted_at,t.reserved_at,o.created_at),
      o.id,o.amount_usd,COALESCE(s.asset_id,bd.asset_id,
         JSON_UNQUOTE(JSON_EXTRACT(t.snapshot_json,'$.Execution.AssetID')),
         JSON_UNQUOTE(JSON_EXTRACT(COALESCE(sq.snapshot_json,bq.snapshot_json,t.snapshot_json),'$.AssetID'))),
      NULL,COALESCE(s.tx_signature,bd.tx_hash,td.dispatch_hash),NULL
      FROM merchant_order o LEFT JOIN sol_deposit_order s ON s.quote_idx=o.sol_quote_idx
      LEFT JOIN merchant_combined_sol_quote sq ON sq.id=o.combined_attempt_id
      LEFT JOIN merchant_base_payment b ON b.quote_idx=o.base_quote_idx
      LEFT JOIN merchant_combined_base_quote bq ON bq.id=o.combined_base_id
      LEFT JOIN base_deposit_order bd ON bd.quote_idx=o.base_quote_idx
      LEFT JOIN merchant_ton_fee_quote t ON t.quote_idx=o.ton_quote_idx
      LEFT JOIN ton_deposit_order td ON td.quote_idx=o.ton_quote_idx WHERE o.state=?
    UNION ALL
    SELECT 'payment','receipt',o.id,o.merchant_id,r.payer_id,0,r.stage,e.created_at,o.id,NULL,
      e.asset_id,r.reason,CONCAT(x.signature,' / ',e.event_kind,' #',e.instruction_index),e.id
      FROM receipts r JOIN merchant_order o ON o.id=r.order_id JOIN chain_transfer_event e ON e.id=r.event_id
      JOIN chain_observed_transaction x ON x.id=e.transaction_id
    UNION ALL
    SELECT 'refund','balance_refund',r.id,o.merchant_id,0,0,r.state,r.created_at,o.id,o.amount_usd,NULL,r.reason,NULL,NULL
      FROM merchant_balance_refund r JOIN merchant_order o ON o.id=r.order_id WHERE r.state IN (?,?)
    UNION ALL
    SELECT 'refund','sol_refund',r.id,o.merchant_id,0,0,r.state,r.submitted_at,o.id,o.amount_usd,NULL,r.reason,r.payout_signature,NULL
      FROM merchant_sol_refund r JOIN merchant_order o ON o.id=r.order_id WHERE r.submitted_at IS NOT NULL AND r.state IN (?,?,?,?,?,?)
    UNION ALL
    SELECT 'refund','base_refund',r.id,o.merchant_id,0,0,r.state,r.submitted_at,o.id,o.amount_usd,NULL,r.reason,r.payout_hash,NULL
      FROM merchant_base_refund r JOIN merchant_order o ON o.id=r.order_id WHERE r.submitted_at IS NOT NULL AND r.state IN (?,?,?,?,?,?)
    UNION ALL
    SELECT 'refund','ton_refund',r.id,o.merchant_id,0,0,r.state,r.submitted_at,o.id,o.amount_usd,NULL,r.reason,r.body_hash,NULL
      FROM merchant_ton_refund r JOIN merchant_order o ON o.id=r.order_id WHERE r.submitted_at IS NOT NULL AND r.state IN (?,?,?,?,?,?)
    UNION ALL
    SELECT 'settlement','settlement',id,merchant_id,0,0,state,submitted_at,NULL,amount_usd,asset_id,review_reason,payout_signature,NULL
      FROM merchant_sol_settlement WHERE submitted_at IS NOT NULL AND state IN (?,?,?,?,?,?)
    UNION ALL
    SELECT 'delivery','delivery',d.id,d.merchant_id,0,d.event_version,d.state,d.created_at,d.order_id,d.amount_usd,NULL,NULL,NULL,NULL
      FROM merchant_delivery d WHERE d.order_id IS NOT NULL AND d.state=?
), totals AS (
    SELECT UTC_TIMESTAMP(3) AS as_of,COUNT(IF(scope='review',1,NULL)) AS reviews,COUNT(IF(scope='payment',1,NULL)) AS payments,
      COUNT(IF(scope='refund',1,NULL)) AS refunds,COUNT(IF(scope='settlement',1,NULL)) AS settlements,
      COUNT(IF(scope='delivery',1,NULL)) AS deliveries FROM work
), visible AS (
    SELECT * FROM work w WHERE (?='all' OR scope=?) ORDER BY %s LIMIT ? OFFSET ?
)
SELECT totals.*,COALESCE(w.kind,'') kind,COALESCE(w.object_id,0) object_id,COALESCE(w.merchant_id,0) merchant_id,
    COALESCE(w.user_id,0) user_id,COALESCE(w.version,0) version,COALESCE(w.stage,'') stage,w.since_at,
    COALESCE(o.order_no,'') order_no,w.amount_usd,COALESCE(w.asset_id,'') asset_id,COALESCE(w.reference,'') reference,
    COALESCE(a.outcome,w.reason,'') reason,COALESCE(d.attempts,0) attempts,COALESCE(a.http_status,0) http_status,
    COALESCE(e.amount_atoms,'') atoms,COALESCE(e.decimals,0) places,COALESCE(w.event_id,0) event_id,
    IF(w.kind='payment',COALESCE(o.sol_quote_idx,sq.quote_idx,o.base_quote_idx,o.ton_quote_idx,''),'') work_quote_idx,
    COALESCE(rv.owner,'') review_owner,rv.due_at review_due_at
    FROM totals LEFT JOIN visible w ON TRUE LEFT JOIN merchant_order o ON o.id=w.order_id
    LEFT JOIN merchant_combined_sol_quote sq ON sq.id=o.combined_attempt_id
    LEFT JOIN (` + paymentreview.ActiveSQL + `) rv ON rv.order_id=o.id AND
      ((w.kind='payment' AND rv.event_id=0 AND rv.quote_idx=COALESCE(o.sol_quote_idx,o.base_quote_idx,o.ton_quote_idx)) OR (w.kind='receipt' AND rv.event_id=w.event_id))
    LEFT JOIN chain_transfer_event e ON e.id=w.event_id
    LEFT JOIN merchant_delivery d ON w.kind='delivery' AND d.id=w.object_id
    LEFT JOIN merchant_delivery_attempt a ON a.delivery_id=d.id AND a.attempt=d.attempts ORDER BY %s`

func (s *Service) AdminWorkbench(ctx context.Context, actor Actor, scope, sort string, page int64) (totals WorkbenchTotals, items []WorkbenchItem, err error) {
	if actor.Realm != Admin {
		return totals, nil, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err = s.check(ctx, s.store, actor, true, false); err != nil {
		return
	}
	switch scope {
	case WorkAll, WorkReview, WorkRefund, WorkSettlement, WorkPayment, WorkDelivery:
	default:
		return totals, nil, apperror.New(apperror.InvalidArgument, nil)
	}
	if page < 1 || page > 1000000 || sort != WorkOldest && sort != WorkNewest {
		return totals, nil, apperror.New(apperror.InvalidArgument, nil)
	}
	direction := "ASC"
	if sort == WorkNewest {
		direction = "DESC"
	}
	order := "w.since_at IS NULL,w.since_at " + direction + ",w.kind,w.object_id,w.version,w.event_id"
	var rows []workRow
	err = s.store.conn.QueryRowsCtx(ctx, &rows, fmt.Sprintf(workbenchSQL, order, order),
		WorkReturning, Pending, MerchantProfile, actionSubmitAddress, ResultSuccess, Pending, rewardtransfer.PendingReview,
		withdrawal.PendingReview, withdrawal.FailureReview, deposit.SolFinalized, WorkCreditReview, WorkOverdue, OrderProcessing, RefundPending, RefundAwaitingFunds,
		RefundPending, SolRefundApproved, SolRefundPaying, SolRefundFeeReview, SolRefundRetryReady, SolRefundExhausted,
		RefundPending, BaseRefundApproved, BaseRefundPaying, BaseRefundFeeReview, BaseRefundRetryReady, BaseRefundExhausted,
		RefundPending, TONRefundApproved, TONRefundPaying, TONRefundFeeReview, TONRefundRetryReady, TONRefundExhausted,
		SettlementPending, SettlementApproved, SettlementRequested, SettlementPaying, SettlementFeeReview, SettlementRetryReady,
		DeliveryAttention, scope, scope, PageSize, (page-1)*PageSize)
	if err != nil {
		return
	}
	for _, r := range rows {
		totals = r.WorkbenchTotals
		if r.Kind == "" {
			continue
		} // empty or past the last page, still return all five counts
		if r.Idx, err = s.Idx(workRealms[r.Kind], r.Object); err != nil {
			return
		}
		if r.MerchantIdx, err = s.Idx(MerchantProfile, r.Merchant); err != nil {
			return
		}
		if r.UserIdx, err = s.Idx(Product, r.User); err != nil {
			return
		}
		if r.EventID != 0 {
			if r.EventIdx, err = s.Idx(TransferEventRealm, r.EventID); err != nil {
				return
			}
			if r.Quantity, err = receiptQuantity(r.Atoms, r.Decimals); err != nil {
				return
			}
		}
		items = append(items, r.WorkbenchItem)
	}
	return
}

func receiptQuantity(atoms string, places int32) (string, error) {
	v, err := decimal.NewFromString(atoms)
	if err != nil || places < 0 || places > 255 {
		return "", fmt.Errorf("invalid receipt amount %q with %d decimals", atoms, places)
	}
	return v.Shift(-places).String(), nil
}
