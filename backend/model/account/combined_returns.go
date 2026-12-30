package account

import (
	"context"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// The return and a subsequent successful payment can coexist on one order.
// They share its public payment reference, but never its outcome.
const (
	CombinedReturnRecord  = "combined_return"
	CombinedSolPrincipal  = "combined_sol_principal"
	CombinedBasePrincipal = "combined_base_principal"
	CombinedTONPrincipal  = "combined_ton_principal"
)

func RecordReference(source string) string {
	if source == CombinedReturnRecord {
		return "payment"
	}
	return source
}

// Follow each independent receipt to the original reservation, not to the
// order's current payer or active quote. Normal change and merchant-initiated
// refunds have no such receipt. A failed TON send may settle its fee without
// delivering the principal, so only a receive hash proves a return.
const combinedReceipts = `
 SELECT q.order_id,q.principal_hold_id AS hold_id,q.id AS attempt_id,'` + CombinedSolPrincipal + `' AS principal,
        r.event_id,r.returned_at IS NOT NULL AS done
 FROM merchant_combined_sol_quote q JOIN merchant_combined_sol_return r ON r.attempt_id=q.id WHERE q.payer_id=?
 UNION ALL
 SELECT q.order_id,q.principal_hold_id,q.id,'` + CombinedBasePrincipal + `',r.event_id,r.returned_at IS NOT NULL
 FROM merchant_combined_base_quote q JOIN merchant_combined_base_return r ON r.attempt_id=q.id WHERE q.payer_id=?
 UNION ALL
 SELECT q.order_id,q.principal_hold_id,q.id,'` + CombinedTONPrincipal + `',r.return_event_id,COALESCE(c.receive_hash,'')<>''
 FROM merchant_ton_fee_quote q JOIN merchant_ton_fee_quote r ON r.return_origin_id=q.id AND r.order_id=q.order_id AND r.payer_id=q.payer_id
 LEFT JOIN merchant_ton_change c ON c.quote_idx=r.quote_idx
 WHERE q.payer_id=? AND r.return_event_id IS NOT NULL`

const combinedReleaseJoin = ` FROM (` + combinedReceipts + `) r
 JOIN chain_transfer_event e ON e.id=r.event_id
 JOIN account_hold h ON h.id=r.hold_id AND h.business_type=r.principal AND h.business_id=r.attempt_id
   AND h.status='` + HoldReleased + `' AND h.resolved_at IS NOT NULL AND h.resolved_voucher_id IS NOT NULL
 JOIN user_account a ON a.id=h.account_id AND a.user_id=? AND a.kind='` + KindUSD + `'`

func combinedReleaseArgs(owner int64) []any {
	return []any{owner, owner, owner, owner}
}

func combinedReturnSource(owner int64) recordSource {
	return recordSource{CombinedReturnRecord, `SELECT o.id,MIN(e.created_at) AS created_at,
        IF(MIN(r.done)=1,'completed','processing') AS status,o.amount_usd,0 AS points,0 AS incoming,
        '' AS order_idx,'' AS asset_id,'' AS quote_idx,0 AS for_other,o.share_token AS order_token` +
		combinedReleaseJoin + ` JOIN merchant_order o ON o.id=r.order_id GROUP BY o.id,o.amount_usd,o.share_token`,
		combinedReleaseArgs(owner)}
}

type ReturnProgress struct {
	ReleasedUSD decimal.Decimal `db:"released_usd"`
	ReleasedAt  time.Time       `db:"released_at"`
	Pending     int             `db:"pending_count"`
	Returned    int             `db:"returned_count"`
}

// Count receipts within a release. Several late transfers never multiply
// the USD amount, and a second attempt may release the same amount again.
func CombinedReturnProgress(ctx context.Context, conn sqlx.SqlConn, owner, order int64) ([]ReturnProgress, error) {
	var rows []ReturnProgress
	err := conn.QueryRowsCtx(ctx, &rows, `SELECT h.amount AS released_usd,h.resolved_at AS released_at,
        COUNT(*)-SUM(r.done) AS pending_count,SUM(r.done) AS returned_count`+combinedReleaseJoin+
		` WHERE r.order_id=? GROUP BY h.id,h.amount,h.resolved_at ORDER BY h.resolved_at DESC,h.id DESC`,
		append(combinedReleaseArgs(owner), order)...)
	return rows, err
}

// Resolve only the displayed releases. A join against individual receipts in
// the paged statement would duplicate a voucher and displace other entries.
func (m *customUserAccountModel) linkCombinedReturns(ctx context.Context, owner int64, entries []StatementEntry) error {
	byVoucher := make(map[int64]*StatementEntry)
	var vouchers []any
	for i := range entries {
		row := &entries[i]
		if row.Activity != HoldReleased {
			continue
		}
		switch row.BusinessType {
		case CombinedSolPrincipal, CombinedBasePrincipal, CombinedTONPrincipal:
			byVoucher[row.VoucherID] = row
			vouchers = append(vouchers, row.VoucherID)
		}
	}
	if len(byVoucher) == 0 {
		return nil
	}
	var links []struct {
		Voucher int64  `db:"voucher_id"`
		Token   string `db:"share_token"`
	}
	err := m.conn.QueryRowsCtx(ctx, &links, `SELECT DISTINCT h.resolved_voucher_id AS voucher_id,o.share_token`+
		combinedReleaseJoin+` JOIN merchant_order o ON o.id=r.order_id WHERE h.resolved_voucher_id IN (?`+
		strings.Repeat(",?", len(vouchers)-1)+")", append(combinedReleaseArgs(owner), vouchers...)...)
	if err != nil {
		return err
	}
	for _, link := range links {
		byVoucher[link.Voucher].MerchantOrderToken = link.Token
	}
	return nil
}
