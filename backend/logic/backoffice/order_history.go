package backoffice

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

const (
	OrderCreatedEvent    = "created"
	OrderClosedEvent     = "closed"
	OrderExpiredEvent    = "expired"
	OrderPaidEvent       = "paid"
	RefundSubmittedEvent = "refund_submitted"
	RefundApprovedEvent  = "refund_approved"
	RefundRejectedEvent  = "refund_rejected"
	RefundReturnedEvent  = "refunded"
	DeliveryQueuedEvent  = "delivery_queued"
	DeliveryAttemptEvent = "delivery_attempt"
)

type OrderEvent struct {
	Kind                  string
	At                    time.Time
	EventVersion, Attempt int64
	Outcome               string
}

type OrderHistory struct {
	Order                  model.MerchantOrder
	PostedAt               time.Time
	PaidBalance, PaidChain decimal.Decimal
	Events                 []OrderEvent
}

func (s *Service) MerchantOrderHistory(ctx context.Context, no string) (OrderHistory, error) {
	row, err := s.FindOrder(ctx, no)
	if err != nil {
		return OrderHistory{}, err
	}
	h := OrderHistory{Order: row, Events: []OrderEvent{{Kind: OrderCreatedEvent, At: row.CreatedAt}}}
	switch row.State {
	case OrderExpired:
		h.Events = append(h.Events, OrderEvent{Kind: OrderExpiredEvent, At: row.ExpiresAt})
	case OrderClosed:
		var closed struct {
			At time.Time `db:"created_at"`
		}
		err = s.store.conn.QueryRowCtx(ctx, &closed, `SELECT created_at FROM backoffice_audit WHERE target_realm=? AND target_id=? AND action=? AND result=? ORDER BY id LIMIT 1`, OrderRealm, row.Id, actionCloseOrder, ResultSuccess)
		if err != nil {
			return h, err
		}
		h.Events = append(h.Events, OrderEvent{Kind: OrderClosedEvent, At: closed.At})
	case OrderPaid:
		if err = s.store.paymentHistory(ctx, &h); err != nil {
			return h, err
		}
		if err = s.store.refundHistory(ctx, &h); err != nil {
			return h, err
		}
		if err = s.store.deliveryHistory(ctx, &h); err != nil {
			return h, err
		}
		slices.SortStableFunc(h.Events, func(a, b OrderEvent) int { return a.At.Compare(b.At) })
	}
	return h, nil
}

// Only the accepted quote referenced by the paid order determines the split.
// An abandoned reservation must never be presented as an actual payment.
func (m *store) paymentHistory(ctx context.Context, h *OrderHistory) error {
	o := h.Order
	var paid struct {
		At      time.Time       `db:"posted_at"`
		Balance decimal.Decimal `db:"balance_usd"`
	}
	err := m.conn.QueryRowCtx(ctx, &paid, `SELECT v.created_at AS posted_at,
        CASE WHEN o.combined_attempt_id IS NOT NULL THEN sol.balance_usd
             WHEN o.combined_base_id IS NOT NULL THEN base.balance_usd
             WHEN o.combined_ton_id IS NOT NULL THEN ton.combined_balance_usd
             WHEN o.sol_quote_idx IS NULL AND o.base_quote_idx IS NULL AND o.ton_quote_idx IS NULL THEN o.amount_usd
             ELSE 0 END AS balance_usd
        FROM merchant_order o
        JOIN ledger_voucher v ON v.business_type=? AND v.business_id=o.id AND v.action=?
        LEFT JOIN merchant_combined_sol_quote sol ON sol.id=o.combined_attempt_id AND sol.order_id=o.id
        LEFT JOIN merchant_combined_base_quote base ON base.id=o.combined_base_id AND base.order_id=o.id
        LEFT JOIN merchant_ton_fee_quote ton ON ton.id=o.combined_ton_id AND ton.order_id=o.id
        WHERE o.id=? AND o.merchant_id=?`, account.BusinessPayment, account.ActionPost, o.Id, o.MerchantId)
	if err != nil {
		return err
	}
	h.PaidBalance, h.PaidChain = paid.Balance, o.AmountUsd.Sub(paid.Balance)
	combined := o.CombinedAttemptId.Valid || o.CombinedBaseId.Valid || o.CombinedTonId.Valid
	if h.PaidBalance.IsNegative() || h.PaidChain.IsNegative() || combined && (h.PaidBalance.IsZero() || h.PaidChain.IsZero()) {
		return errors.New("invalid merchant payment split")
	}
	h.PostedAt = paid.At
	h.Events = append(h.Events, OrderEvent{Kind: OrderPaidEvent, At: paid.At})
	return nil
}

func (m *store) refundHistory(ctx context.Context, h *OrderHistory) error {
	o := h.Order
	var rows []struct {
		State     string       `db:"state"`
		Submitted time.Time    `db:"submitted_at"`
		Reviewed  sql.NullTime `db:"reviewed_at"`
		Returned  sql.NullTime `db:"returned_at"`
	}
	// Balance refunds settle at approval. Chain approval and actual return
	// are separate events. Unsubmitted chain quotes are not applications.
	table := ""
	switch {
	case o.SolQuoteIdx.Valid:
		table = "merchant_sol_refund"
	case o.BaseQuoteIdx.Valid:
		table = "merchant_base_refund"
	case o.TonQuoteIdx.Valid:
		table = "merchant_ton_refund"
	}
	query := `SELECT state,created_at AS submitted_at,reviewed_at,NULL AS returned_at FROM merchant_balance_refund WHERE order_id=? ORDER BY attempt`
	if table != "" {
		query = "SELECT state,submitted_at,reviewed_at,returned_at FROM " + table + " WHERE order_id=? AND submitted_at IS NOT NULL ORDER BY id"
	}
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, o.Id); err != nil {
		return err
	}
	for _, r := range rows {
		h.Events = append(h.Events, OrderEvent{Kind: RefundSubmittedEvent, At: r.Submitted})
		if r.Reviewed.Valid {
			kind := RefundApprovedEvent
			if r.State == RefundRejected {
				kind = RefundRejectedEvent
			} else if table == "" && r.State == RefundCompleted {
				kind = RefundReturnedEvent
			}
			h.Events = append(h.Events, OrderEvent{Kind: kind, At: r.Reviewed.Time})
		}
		if r.Returned.Valid {
			h.Events = append(h.Events, OrderEvent{Kind: RefundReturnedEvent, At: r.Returned.Time})
		}
	}
	return nil
}

func (m *store) deliveryHistory(ctx context.Context, h *OrderHistory) error {
	var rows []struct {
		ID      int64          `db:"id"`
		Version int64          `db:"event_version"`
		Queued  time.Time      `db:"created_at"`
		Attempt sql.NullInt64  `db:"attempt"`
		Outcome sql.NullString `db:"outcome"`
		At      sql.NullTime   `db:"attempt_at"`
	}
	err := m.conn.QueryRowsCtx(ctx, &rows, `SELECT d.id,d.event_version,d.created_at,a.attempt,a.outcome,COALESCE(a.finished_at,a.started_at) AS attempt_at
        FROM merchant_delivery d LEFT JOIN merchant_delivery_attempt a ON a.delivery_id=d.id
        WHERE d.merchant_id=? AND d.order_id=? ORDER BY d.id,a.attempt`, h.Order.MerchantId, h.Order.Id)
	if err != nil {
		return err
	}
	var last int64
	for _, r := range rows {
		if r.ID != last {
			h.Events = append(h.Events, OrderEvent{Kind: DeliveryQueuedEvent, At: r.Queued, EventVersion: r.Version})
			last = r.ID
		}
		if r.Attempt.Valid {
			h.Events = append(h.Events, OrderEvent{Kind: DeliveryAttemptEvent, At: r.At.Time, Attempt: r.Attempt.Int64, Outcome: r.Outcome.String, EventVersion: r.Version})
		}
	}
	return nil
}
