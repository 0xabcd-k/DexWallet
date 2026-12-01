package deposit

import (
	"context"
	"time"
)

type PendingDeposit struct {
	QuoteIdx    string    `db:"quote_idx"`
	OrderIdx    string    `db:"order_idx"`
	AssetID     string    `db:"asset_id"`
	TargetUSD   string    `db:"target_usd"`
	ConfirmedAt time.Time `db:"confirmed_at"`
	State       string    `db:"state"`
}

func (m *customDepositQuoteConfirmationModel) PendingSelf(ctx context.Context, owner int64, before string, limit int) ([]PendingDeposit, error) {
	query := `SELECT q.quote_idx, q.confirmed_at, q.snapshot_json->>'$.AssetID' AS asset_id,
		q.snapshot_json->>'$.TargetUSD' AS target_usd,
		COALESCE(s.order_idx, NULLIF(q.snapshot_json->>'$.SolOrderIdx',''), q.quote_idx) AS order_idx,
		CASE WHEN s.accepted_at IS NOT NULL THEN
			CASE s.execution_state WHEN 'waiting' THEN 'accepted' ELSE s.execution_state END
			ELSE COALESCE(b.state, r.state, t.state, 'awaiting_signature') END AS state
		FROM deposit_quote_confirmation q
		LEFT JOIN sol_deposit_order s ON s.quote_idx=q.quote_idx
		LEFT JOIN base_deposit_order b ON b.quote_idx=q.quote_idx
		LEFT JOIN tron_deposit_order r ON r.quote_idx=q.quote_idx
		LEFT JOIN ton_deposit_order t ON t.quote_idx=q.quote_idx
		WHERE q.user_id=? AND JSON_EXTRACT(q.snapshot_json,'$.MerchantOrderIdx') IS NULL AND COALESCE(JSON_TYPE(JSON_EXTRACT(q.snapshot_json,'$.Beneficiary')),'NULL')='NULL'
		AND COALESCE(s.credit_voucher_id,b.credit_voucher_id,r.credit_voucher_id,t.credit_voucher_id) IS NULL
		AND (COALESCE(s.accepted_at,b.accepted_at,r.accepted_at,t.accepted_at) IS NOT NULL
			OR (q.quote_expires_at > CURRENT_TIMESTAMP(3) AND (
				NULLIF(q.snapshot_json->>'$.SolOrderIdx','') IS NOT NULL
				OR CAST(q.snapshot_json->>'$.BaseValidBefore' AS UNSIGNED) > 0
				OR NULLIF(q.snapshot_json->>'$.TRONReference.ID','') IS NOT NULL
				OR CAST(q.snapshot_json->>'$.TON.ValidUntil' AS UNSIGNED) > 0)))`
	args := []any{owner}
	if before != "" {
		// The anchor remains available after the order is credited or its quote expires.
		query += ` AND (q.confirmed_at,q.quote_idx) < (SELECT confirmed_at,quote_idx
			FROM deposit_quote_confirmation WHERE user_id=? AND quote_idx=?)`
		args = append(args, owner, before)
	}
	query += " ORDER BY q.confirmed_at DESC, q.quote_idx DESC LIMIT ?"
	var rows []PendingDeposit
	err := m.conn.QueryRowsCtx(ctx, &rows, query, append(args, limit)...)
	return rows, err
}
