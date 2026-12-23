package backoffice

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/paymentreview"
)

// Reuse the current signature and its latest assignment. A scheduled handoff
// becomes actionable again only when the next check is due.
var channelReviewSQL = `WITH due AS (
 SELECT CASE
   WHEN kind IN (?,?) THEN ?
   WHEN kind IN (?,?) THEN ?
   WHEN kind IN (?,?) THEN ?
 END network_id, kind, source_id, order_id, event_id, quote_idx, due_at
 FROM (` + paymentreview.ActiveSQL + `) active_reviews WHERE due_at<=UTC_TIMESTAMP(3)
), ranked AS (
 SELECT *,COUNT(*) OVER (PARTITION BY network_id) due_count,
 ROW_NUMBER() OVER (PARTITION BY network_id ORDER BY due_at,kind,source_id) position_in_queue
 FROM due
)
SELECT network_id, due_count, due_at, order_id, event_id, quote_idx FROM ranked WHERE position_in_queue=1`

type ChannelReview struct {
	Count                        int64
	OldestDueAt                  time.Time
	OrderIdx, QuoteIdx, EventIdx string
}

func (s *Service) AdminChannelReviews(ctx context.Context, actor Actor) (map[string]ChannelReview, error) {
	if actor.Realm != Admin {
		return nil, apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, actor, true, false); err != nil {
		return nil, err
	}
	var rows []struct {
		Network  string    `db:"network_id"`
		Count    int64     `db:"due_count"`
		DueAt    time.Time `db:"due_at"`
		OrderID  int64     `db:"order_id"`
		EventID  int64     `db:"event_id"`
		QuoteIdx string    `db:"quote_idx"`
	}
	err := s.store.conn.QueryRowsCtx(ctx, &rows, channelReviewSQL,
		paymentreview.Payment, paymentreview.Refund, chainassets.SolanaDevnet,
		paymentreview.BasePayment, paymentreview.BaseRefund, chainassets.BaseSepolia,
		paymentreview.TONPayment, paymentreview.TONRefund, chainassets.TONTestnet)
	if err != nil {
		return nil, err
	}
	result := make(map[string]ChannelReview, len(rows))
	for _, r := range rows {
		item := ChannelReview{Count: r.Count, OldestDueAt: r.DueAt}
		if item.OrderIdx, err = s.Idx(OrderRealm, r.OrderID); err != nil {
			return nil, err
		}
		if r.EventID != 0 {
			if item.EventIdx, err = s.Idx(TransferEventRealm, r.EventID); err != nil {
				return nil, err
			}
		} else {
			item.QuoteIdx = r.QuoteIdx
		}
		result[r.Network] = item
	}
	return result, nil
}
