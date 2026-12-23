package backoffice

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/shopspring/decimal"
)

const (
	OrderExportLimit   = 1000
	OrderExportReady   = "ready"
	OrderExportTooMany = "too_many"
	OrderFilterNone    = "none"
)

type OrderFilter struct {
	View, OrderNo, OrderIdx, CreatedFrom, CreatedTo          string
	MinUSD, MaxUSD, PaymentState, RefundState, DeliveryState string
}

// A search may start at zero even though a payment must be positive.
func orderAmountBound(value string) (decimal.Decimal, error) {
	switch value {
	case "", "0", "0.0", "0.00":
		return decimal.Zero, nil
	default:
		return transfer.ParseAmount(value)
	}
}

func (s *Service) orderPredicate(f OrderFilter) (string, []any, error) {
	view, ok := orderViews[f.View]
	invalid := apperror.New(apperror.InvalidArgument, nil)
	if !ok || f.OrderNo != "" && !orderNumber.MatchString(f.OrderNo) {
		return "", nil, invalid
	}
	conditions := []string{view}
	var args []any
	add := func(condition string, value any) {
		conditions = append(conditions, condition)
		args = append(args, value)
	}
	if f.OrderNo != "" {
		add("order_no=?", f.OrderNo)
	}
	if f.OrderIdx != "" {
		id, err := s.Decode(OrderRealm, f.OrderIdx)
		if err != nil || id <= 0 {
			return "", nil, invalid
		}
		add("id=?", id)
	}
	if !validMerchantDates(f.CreatedFrom, f.CreatedTo) {
		return "", nil, invalid
	}
	if f.CreatedFrom != "" {
		add("created_at>=?", f.CreatedFrom)
	}
	if f.CreatedTo != "" {
		add("created_at<=?", f.CreatedTo+" 23:59:59.999999")
	}

	minUSD, err := orderAmountBound(f.MinUSD)
	if err != nil {
		return "", nil, invalid
	}
	if f.MinUSD != "" {
		add("amount_usd>=?", minUSD)
	}
	if f.MaxUSD != "" {
		maxUSD, err := orderAmountBound(f.MaxUSD)
		if err != nil || maxUSD.LessThan(minUSD) {
			return "", nil, invalid
		}
		add("amount_usd<=?", maxUSD)
	}
	for _, state := range []struct {
		value, condition string
		allowed          []string
	}{
		{f.PaymentState, "state=?", []string{OrderOpen, OrderProcessing, OrderExpired, OrderPaid, OrderClosed}},
		{f.RefundState, "refund_state=?", []string{OrderFilterNone, RefundAwaitingFunds, RefundPending, SolRefundApproved, SolRefundPaying, SolRefundFeeReview, SolRefundExhausted, SolRefundRetryReady, RefundCompleted, RefundRejected}},
		{f.DeliveryState, "delivery_state=?", []string{OrderFilterNone, DeliveryPending, DeliverySending, DeliveryDone, DeliveryAttention}},
	} {
		if state.value == "" {
			continue
		}
		if !slices.Contains(state.allowed, state.value) {
			return "", nil, invalid
		}
		if state.value == OrderFilterNone {
			state.value = ""
		}
		add(state.condition, state.value)
	}
	return strings.Join(conditions, " AND "), args, nil
}

func (s *Service) OrderList(ctx context.Context, page int64, f OrderFilter) ([]OrderListItem, error) {
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	return s.readOrders(ctx, f, PageSize, (page-1)*PageSize)
}

// Read the entire export in one database snapshot. Never publish a partial file.
func (s *Service) OrderExport(ctx context.Context, f OrderFilter) ([]OrderListItem, string, error) {
	rows, err := s.readOrders(ctx, f, OrderExportLimit+1, 0)
	if err != nil {
		return nil, "", err
	}
	if len(rows) > OrderExportLimit {
		return nil, OrderExportTooMany, nil
	}
	return rows, OrderExportReady, nil
}

func (s *Service) readOrders(ctx context.Context, f OrderFilter, limit, offset int64) ([]OrderListItem, error) {
	p, _, err := s.orderOwner(ctx, s.store, false)
	if err != nil {
		return nil, err
	}
	return s.merchantOrders(ctx, p.MerchantID, f, limit, offset)
}

func (s *Service) merchantOrders(ctx context.Context, merchantID int64, f OrderFilter, limit, offset int64) ([]OrderListItem, error) {
	predicate, args, err := s.orderPredicate(f)
	if err != nil {
		return nil, err
	}
	sort := "id DESC"
	if f.View == OrderViewToday {
		sort = "posted_at DESC, id DESC"
	}
	query := "SELECT * FROM (" + merchantOrderFacts + ") facts WHERE " + predicate + " ORDER BY " + sort + " LIMIT ? OFFSET ?"
	params := append(orderFactArgs(merchantID), args...)
	var rows []OrderListItem
	err = s.store.conn.QueryRowsCtx(ctx, &rows, query, append(params, limit, offset)...)
	return rows, err
}

func validMerchantDates(from, to string) bool {
	if from != "" && to != "" && from > to {
		return false
	}
	for _, value := range []string{from, to} {
		if value == "" {
			continue
		}
		day, err := time.Parse(time.DateOnly, value)
		if err != nil || day.Year() < 1000 {
			return false
		}
	}
	return true
}
