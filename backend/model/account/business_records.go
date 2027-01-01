package account

import (
	"context"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// A record represents one original order, regardless of how many holds or
// ledger entries it produced. Only the payer's own deposits can appear here.
type BusinessRecord struct {
	CounterpartyNickname string          `db:"counterparty_nickname"`
	TaskTitle            string          `db:"task_title"`
	Source               string          `db:"source"`
	ID                   int64           `db:"id"`
	OrderIdx             string          `db:"order_idx"`
	CreatedAt            time.Time       `db:"created_at"`
	Status               string          `db:"status"`
	AmountUSD            decimal.Decimal `db:"amount_usd"`
	Points               decimal.Decimal `db:"points"`
	Incoming             bool            `db:"incoming"`
	AssetID              string          `db:"asset_id"`
	QuoteIdx             string          `db:"quote_idx"`
	ForOther             bool            `db:"for_other"`
	OrderToken           string          `db:"order_token"`
}

type RecordCursor struct {
	At       time.Time
	Source   string
	ID       int64
	OrderIdx string
}

type RecordQuery struct {
	Payments bool
	Chain    bool
	Status   string
	Filter   StatementFilter
	Before   RecordCursor
	Limit    int
}

// Each branch binds its owner independently. The cursor and optional public
// reference are predicates within those rows, never selectors for the owner.
type recordSource struct {
	name, query string
	owners      []any
}

func accountSources(owner int64) []recordSource {
	return []recordSource{
		{"transfer", `SELECT id, created_at, 'completed' AS status, amount AS amount_usd, 0 AS points, recipient_id=? AS incoming,
            '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
            FROM transfer_order WHERE (sender_id=? OR recipient_id=?) AND voucher_id IS NOT NULL`, []any{owner, owner, owner}},
		{"reward_transfer", `SELECT id,created_at,
            CASE status WHEN 'pending_review' THEN 'processing' WHEN 'completed' THEN 'completed' WHEN 'rejected' THEN 'failed' END AS status,
            amount AS amount_usd,0 AS points,0 AS incoming,'' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
            FROM reward_transfer WHERE user_id=?`, []any{owner}},
		{"reward", `SELECT id,created_at,'completed' AS status,reward_usd AS amount_usd,points,0 AS incoming,
            '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
            FROM reward_grant WHERE user_id=?`, []any{owner}},
		{"point_draw", `SELECT id,created_at,'completed' AS status,reward_usd AS amount_usd,cost_points AS points,0 AS incoming,
            '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
            FROM point_draw WHERE user_id=?`, []any{owner}},
		balancePaymentSource(owner),
	}
}

func chainSources(owner int64) []recordSource {
	return []recordSource{
		// An accepted signature is not an account credit. In particular a finalized
		// Solana deposit stays in progress until the USD voucher exists.
		{"deposit", `SELECT 0 AS id,COALESCE(s.accepted_at,b.accepted_at,r.accepted_at,t.accepted_at) AS created_at,
            CASE WHEN COALESCE(s.credit_voucher_id,b.credit_voucher_id,r.credit_voucher_id,t.credit_voucher_id) IS NOT NULL THEN 'completed'
                 WHEN COALESCE(s.failure_fee_outcome,b.failure_fee_outcome,t.failure_fee_outcome)='not_executed'
                      OR s.execution_state='expired_unpaid' THEN 'cancelled'
                 WHEN COALESCE(s.execution_state,b.state,r.state,t.state)='failed' THEN 'failed'
                 ELSE 'processing' END AS status,
            COALESCE(s.credited_usd,b.credited_usd,r.credited_usd,t.credited_usd,q.snapshot_json->>'$.TargetUSD') AS amount_usd,
            0 AS points,0 AS incoming,COALESCE(s.order_idx,q.quote_idx) AS order_idx,q.snapshot_json->>'$.AssetID' AS asset_id,
            q.quote_idx, (q.snapshot_json->>'$.Beneficiary.Idx' IS NOT NULL) AS for_other,'' AS order_token
            FROM deposit_quote_confirmation q
            LEFT JOIN sol_deposit_order s ON s.quote_idx=q.quote_idx
            LEFT JOIN base_deposit_order b ON b.quote_idx=q.quote_idx
            LEFT JOIN tron_deposit_order r ON r.quote_idx=q.quote_idx
            LEFT JOIN ton_deposit_order t ON t.quote_idx=q.quote_idx
            WHERE q.user_id=? AND JSON_EXTRACT(q.snapshot_json,'$.MerchantOrderIdx') IS NULL
            AND COALESCE(s.accepted_at,b.accepted_at,r.accepted_at,t.accepted_at) IS NOT NULL`, []any{owner}},
		chainPaymentSource(owner),
	}
}

func balancePaymentSource(owner int64) recordSource {
	return recordSource{"payment", `SELECT p.id,p.created_at,'completed' AS status,p.amount_usd,0 AS points,0 AS incoming,
            '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,o.share_token AS order_token
            FROM merchant_balance_payment p JOIN merchant_order o ON o.id=p.id WHERE p.payer_id=? AND o.state='paid'`, []any{owner}}
}

func chainPaymentSource(owner int64) recordSource {
	// Only report the merchant payment bound to this payer and to the
	// current order. A previous, superseded quote grants no receipt access.
	return recordSource{"payment", `SELECT o.id,COALESCE(s.accepted_at,b.accepted_at,t.accepted_at) AS created_at,
            IF(o.state='paid','completed','processing') AS status,o.amount_usd,0 AS points,0 AS incoming,
            '' AS order_idx,q.snapshot_json->>'$.AssetID' AS asset_id,'' AS quote_idx,0 AS for_other,o.share_token AS order_token
            FROM deposit_quote_confirmation q
            LEFT JOIN sol_deposit_order s ON s.quote_idx=q.quote_idx
            LEFT JOIN merchant_base_payment b ON b.quote_idx=q.quote_idx AND b.payer_id=q.user_id
            LEFT JOIN merchant_ton_fee_quote t ON t.quote_idx=q.quote_idx AND t.payer_id=q.user_id
            JOIN merchant_order o ON (o.sol_quote_idx=s.quote_idx AND o.sol_payer_id=q.user_id)
                OR (o.base_quote_idx=b.quote_idx AND o.id=b.order_id) OR (o.ton_quote_idx=t.quote_idx AND o.id=t.order_id)
            WHERE q.user_id=? AND o.state IN ('processing','paid') AND COALESCE(s.accepted_at,b.accepted_at,t.accepted_at) IS NOT NULL`, []any{owner}}
}

func paymentSources(owner int64, app bool) []recordSource {
	sources := []recordSource{
		{"transfer", `SELECT id,created_at,'completed' AS status,amount AS amount_usd,0 AS points,0 AS incoming,
            '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
            FROM transfer_order WHERE sender_id=? AND voucher_id IS NOT NULL`, []any{owner}},
		balancePaymentSource(owner),
	}
	if !app {
		return sources
	}
	// A reservation belongs to the payer only while the order still points to it.
	// Acceptance removes it from this branch in the same transaction.
	return append(sources, chainPaymentSource(owner), recordSource{"payment", `SELECT o.id,r.reserved_at AS created_at,
            'processing' AS status,o.amount_usd,0 AS points,0 AS incoming,'' AS order_idx,
            r.asset_id,'' AS quote_idx,0 AS for_other,o.share_token AS order_token
            FROM (
              SELECT o.id,s.reserved_at,s.snapshot_json->>'$.AssetID' AS asset_id
              FROM merchant_combined_sol_quote s JOIN merchant_order o ON o.id=s.order_id AND o.combined_attempt_id=s.id
              WHERE s.payer_id=? AND s.state='reserved_unsigned'
              UNION ALL
              SELECT o.id,b.reserved_at,b.snapshot_json->>'$.AssetID'
              FROM merchant_combined_base_quote b JOIN merchant_order o ON o.id=b.order_id AND o.combined_base_id=b.id
              WHERE b.payer_id=? AND b.state='reserved_unsigned'
              UNION ALL
              SELECT o.id,t.reserved_at,t.snapshot_json->>'$.AssetID'
              FROM merchant_ton_fee_quote t JOIN merchant_order o ON o.id=t.order_id AND o.combined_ton_id=t.id
              WHERE t.payer_id=? AND t.active_slot=1 AND t.accepted_at IS NULL
            ) r JOIN merchant_order o ON o.id=r.id WHERE o.state='processing' AND r.reserved_at IS NOT NULL`, []any{owner, owner, owner}})
}

const recordOrder = " ORDER BY created_at DESC,source DESC,id DESC,order_idx DESC LIMIT ?"

func historySources(owner int64, q RecordQuery) []recordSource {
	if q.Payments {
		return paymentSources(owner, q.Chain)
	}
	var sources []recordSource
	if q.Chain {
		sources = chainSources(owner)
	} else {
		sources = accountSources(owner)
	}
	// An independent return is also visible from the payer's USD history.
	sources = append(sources, combinedReturnSource(owner))
	// Confirmed USD withdrawals already have a shared read-only receipt.
	sources = append(sources, recordSource{"withdrawal", `SELECT id,created_at,
        CASE WHEN status='completed' THEN 'completed' WHEN status IN ('failed','failure_review','rejected') THEN 'failed'
             WHEN status IN ('cancelled','requote') THEN 'cancelled' ELSE 'processing' END AS status,
        total_usd AS amount_usd,0 AS points,0 AS incoming,'' AS order_idx,asset_id,'' AS quote_idx,0 AS for_other,'' AS order_token
        FROM usd_withdrawal WHERE user_id=? AND hold_id IS NOT NULL`, []any{owner}})
	return sources
}

func (m *customUserAccountModel) ListBusinessRecords(ctx context.Context, owner int64, q RecordQuery) ([]BusinessRecord, error) {
	var parts []string
	var args []any
	for _, source := range historySources(owner, q) {
		id := q.Filter.BusinessIDs[RecordReference(source.name)]
		if q.Filter.BusinessIDs != nil && (source.name == "deposit" || id == 0) || q.Filter.DepositOrderIdx != "" && source.name != "deposit" {
			continue
		}
		// The inner limit bounds the merge even for long account histories.
		query := "(SELECT ? AS source, r.* FROM (" + source.query + ") r WHERE 1=1"
		args = append(args, source.name)
		args = append(args, source.owners...)
		if q.Status != "" {
			query += " AND status=?"
			args = append(args, q.Status)
		}
		if id > 0 {
			query += " AND id=?"
			args = append(args, id)
		}
		if q.Filter.DepositOrderIdx != "" {
			query += " AND order_idx=?"
			args = append(args, q.Filter.DepositOrderIdx)
		}
		if c := q.Before; !c.At.IsZero() {
			query += " AND (created_at,?,id,order_idx)<(?,?,?,?)"
			args = append(args, source.name, c.At, c.Source, c.ID, c.OrderIdx)
		}
		parts = append(parts, query+recordOrder+")")
		args = append(args, q.Limit)
	}
	if len(parts) == 0 {
		return nil, nil
	}
	var rows []BusinessRecord
	// Resolve display fields only for this page of owner-scoped original orders.
	query := `SELECT h.*,COALESCE(peer.nickname,'') AS counterparty_nickname,COALESCE(c.task_title,'') AS task_title
        FROM (` + strings.Join(parts, " UNION ALL ") + recordOrder + `) h
        LEFT JOIN transfer_order x ON h.source='transfer' AND x.id=h.id
        LEFT JOIN user peer ON peer.id=IF(h.incoming,x.sender_id,x.recipient_id)
        LEFT JOIN reward_grant g ON h.source='reward' AND g.id=h.id
        LEFT JOIN task_completion c ON c.id=g.completion_id
        ORDER BY h.created_at DESC,h.source DESC,h.id DESC,h.order_idx DESC`
	err := m.conn.QueryRowsCtx(ctx, &rows, query, append(args, q.Limit)...)
	return rows, err
}
