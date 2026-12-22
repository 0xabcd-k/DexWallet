package backoffice

import (
	"context"
	"database/sql"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

type MerchantDashboard struct {
	Profile         Onboarding      `db:"-"`
	AsOf            time.Time       `db:"as_of"`
	OrderCount      int64           `db:"order_count"`
	TodayPaidCount  int64           `db:"today_paid_count"`
	TodayPaid       decimal.Decimal `db:"today_paid_usd"`
	OpenCount       int64           `db:"open_count"`
	ProcessingCount int64           `db:"processing_count"`
	RefundingCount  int64           `db:"refunding_count"`
	Refunding       decimal.Decimal `db:"refunding_usd"`
	AttentionCount  int64           `db:"attention_count"`
	RefundHeld      decimal.Decimal `db:"refund_held_usd"`
	SettlementHeld  decimal.Decimal `db:"settlement_held_usd"`
	Available       decimal.Decimal `db:"available_usd"`
}

type OrderListItem struct {
	model.MerchantOrder
	PostedAt      sql.NullTime `db:"posted_at"`
	RefundState   string       `db:"refund_state"`
	DeliveryState string       `db:"delivery_state"`
}

// Keep one row per order. Only submitted attempts count, including a rejection
// whose active key has already been released. A failed callback takes priority
// over any delivery that succeeded for the same order.
const merchantOrderFacts = `SELECT o.*, v.created_at AS posted_at,
    COALESCE(CASE WHEN o.state<>? THEN ''
        WHEN o.sol_quote_idx IS NOT NULL THEN (SELECT state FROM merchant_sol_refund WHERE order_id=o.id AND submitted_at IS NOT NULL ORDER BY id DESC LIMIT 1)
        WHEN o.base_quote_idx IS NOT NULL THEN (SELECT state FROM merchant_base_refund WHERE order_id=o.id AND submitted_at IS NOT NULL ORDER BY id DESC LIMIT 1)
        WHEN o.ton_quote_idx IS NOT NULL THEN (SELECT state FROM merchant_ton_refund WHERE order_id=o.id AND submitted_at IS NOT NULL ORDER BY id DESC LIMIT 1)
        ELSE (SELECT state FROM merchant_balance_refund WHERE order_id=o.id ORDER BY attempt DESC LIMIT 1)
    END,'') AS refund_state,
    COALESCE((SELECT d.state FROM merchant_delivery d WHERE d.order_id=o.id AND d.merchant_id=o.merchant_id
        ORDER BY FIELD(d.state,?,?,?,?) DESC LIMIT 1),'') AS delivery_state
    FROM (` + orderSelect + ` WHERE merchant_id=?) o
    LEFT JOIN ledger_voucher v ON o.state=? AND v.business_type=? AND v.business_id=o.id AND v.action=?`

func orderFactArgs(merchantID int64) []any {
	return []any{OrderPaid, DeliveryDone, DeliveryPending, DeliverySending, DeliveryAttention, merchantID, OrderPaid, account.BusinessPayment, account.ActionPost}
}

// Both the totals and their drill-down lists use database time and the same predicates.
const (
	todayPaidSQL       = "posted_at >= UTC_DATE() AND posted_at < UTC_DATE() + INTERVAL 1 DAY"
	openOrderSQL       = "state='" + OrderOpen + "'"
	processingOrderSQL = "state='" + OrderProcessing + "'"
	refundActionSQL    = "refund_state IN ('" + RefundAwaitingFunds + "','" + SolRefundFeeReview + "','" + SolRefundRetryReady + "','" + SolRefundExhausted + "')"
	refundingSQL       = "(" + refundActionSQL + " OR refund_state IN ('" + RefundPending + "','" + SolRefundApproved + "','" + SolRefundPaying + "'))"
	attentionSQL       = "(delivery_state='" + DeliveryAttention + "' OR " + refundActionSQL + ")"
)

const dashboardSQL = `SELECT UTC_TIMESTAMP(3) AS as_of, totals.*,
    COALESCE(refund_held_usd,0) AS refund_held_usd, COALESCE(settlement_held_usd,0) AS settlement_held_usd,
    COALESCE(` + availablePayableSQL + `,0) AS available_usd
    FROM (SELECT COUNT(*) AS order_count,
        COUNT(IF(` + todayPaidSQL + `,1,NULL)) AS today_paid_count,
        COALESCE(SUM(IF(` + todayPaidSQL + `,amount_usd,0)),0) AS today_paid_usd,
        COUNT(IF(` + openOrderSQL + `,1,NULL)) AS open_count,
        COUNT(IF(` + processingOrderSQL + `,1,NULL)) AS processing_count,
        COUNT(IF(` + refundingSQL + `,1,NULL)) AS refunding_count,
        COALESCE(SUM(IF(` + refundingSQL + `,amount_usd,0)),0) AS refunding_usd,
        COUNT(IF(` + attentionSQL + `,1,NULL)) AS attention_count
        FROM (` + merchantOrderFacts + `) facts) totals
    LEFT JOIN merchant_payable ON merchant_id=?`

func (s *Service) OwnMerchantDashboard(ctx context.Context, actor Actor) (v MerchantDashboard, err error) {
	v.Profile, err = s.OwnOnboarding(ctx, actor)
	if err != nil || (v.Profile.State != Active && v.Profile.State != Paused) {
		return v, err
	}
	id := v.Profile.MerchantID
	err = s.store.conn.QueryRowCtx(ctx, &v, dashboardSQL, append(orderFactArgs(id), id)...)
	return v, err
}

const (
	OrderViewAll        = "all"
	OrderViewToday      = "today"
	OrderViewOpen       = "open"
	OrderViewProcessing = "processing"
	OrderViewRefunding  = "refunding"
	OrderViewAttention  = "attention"
)

var orderViews = map[string]string{
	OrderViewAll:        "TRUE",
	OrderViewToday:      todayPaidSQL,
	OrderViewOpen:       openOrderSQL,
	OrderViewProcessing: processingOrderSQL,
	OrderViewRefunding:  refundingSQL,
	OrderViewAttention:  attentionSQL,
}
