package deposit

import (
	"context"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type BeneficiaryPayment struct {
	AssetID        string    `db:"asset_id"`
	QuoteIdx       string    `db:"quote_idx"`
	BeneficiaryIdx string    `db:"beneficiary_idx"`
	PayQuantity    string    `db:"pay_quantity"`
	GrossUSD       string    `db:"gross_usd"`
	TargetUSD      string    `db:"target_usd"`
	AcceptedAt     time.Time `db:"accepted_at"`
}

func listBeneficiaryPayments(ctx context.Context, conn sqlx.SqlConn, table, assetColumn string, payer int64, before string, assets []string, limit int) ([]BeneficiaryPayment, error) {
	query := `SELECT o.quote_idx, ` + assetColumn + ` AS asset_id, q.snapshot_json->>'$.Beneficiary.Idx' AS beneficiary_idx,
     COALESCE(q.snapshot_json->>'$.GrossUSD', '') AS gross_usd, q.snapshot_json->>'$.PayQuantity' AS pay_quantity, q.snapshot_json->>'$.TargetUSD' AS target_usd, o.accepted_at
     FROM deposit_quote_confirmation q JOIN ` + table + ` o ON o.quote_idx=q.quote_idx
     WHERE q.user_id=? AND o.accepted_at IS NOT NULL AND q.snapshot_json->>'$.Beneficiary.Idx' IS NOT NULL`
	args := []any{payer}
	if len(assets) > 0 {
		placeholders := make([]string, len(assets))
		for i, asset := range assets {
			placeholders[i] = "?"
			args = append(args, asset)
		}
		query += " AND " + assetColumn + " IN (" + strings.Join(placeholders, ",") + ")"
	}
	if before != "" {
		query += ` AND o.id < (SELECT prev.id FROM ` + table + ` prev JOIN deposit_quote_confirmation owner ON owner.quote_idx=prev.quote_idx WHERE prev.quote_idx=? AND owner.user_id=?)`
		args = append(args, before, payer)
	}
	query += " ORDER BY o.id DESC LIMIT ?"
	var rows []BeneficiaryPayment
	err := conn.QueryRowsCtx(ctx, &rows, query, append(args, limit)...)
	return rows, err
}
