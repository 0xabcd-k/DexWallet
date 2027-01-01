package account

import (
	"context"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// PrepareCredit leaves an existing balance untouched and takes the same unique
// key lock as concurrent first credits. Callers order all account locks first.
func (m *customUserAccountModel) PrepareCredit(ctx context.Context, userID int64, kind string) error {
	_, err := m.conn.ExecCtx(ctx, "INSERT INTO user_account(user_id,kind) VALUES(?,?) ON DUPLICATE KEY UPDATE id=id", userID, kind)
	return err
}

func (m *customUserAccountModel) FindForUpdate(ctx context.Context, userID int64, kind string) (*UserAccount, error) {
	var row UserAccount
	err := m.conn.QueryRowCtx(ctx, &row, "SELECT "+userAccountRows+" FROM user_account WHERE user_id=? AND kind=? FOR UPDATE", userID, kind)
	return &row, err
}

func (m *customUserAccountModel) SetBalances(ctx context.Context, id int64, balance, held decimal.Decimal) error {
	_, err := m.conn.ExecCtx(ctx, "UPDATE user_account SET balance=?,held_balance=? WHERE id=?", balance, held, id)
	return err
}

// StatementEntry deliberately omits counterpart accounts and system entries.
type StatementEntry struct {
	CounterpartyNickname string          `db:"counterparty_nickname"`
	TaskTitle            string          `db:"task_title"`
	Activity             string          `db:"activity"`
	MerchantOrderToken   string          `db:"merchant_order_token"`
	ID                   int64           `db:"id"`
	VoucherID            int64           `db:"voucher_id"`
	BusinessType         string          `db:"business_type"`
	DepositOrderIdx      string          `db:"deposit_order_idx"`
	DepositAssetID       string          `db:"deposit_asset_id"`
	DepositSelfFunded    bool            `db:"deposit_self_funded"`
	BusinessID           int64           `db:"business_id"`
	Action               string          `db:"action"`
	Kind                 string          `db:"kind"`
	Unit                 string          `db:"unit"`
	Side                 string          `db:"side"`
	Amount               decimal.Decimal `db:"amount"`
	BalanceAfter         decimal.Decimal `db:"balance_after"`
	BalancePart          string          `db:"balance_part"`
	CreatedAt            time.Time       `db:"created_at"`
}

type StatementFilter struct {
	Kind, Activity  string
	DepositOrderIdx string
	// A non-nil map restricts the query even if no namespace could decode the idx.
	BusinessIDs map[string]int64
}

// A consume voucher can also credit the recipient's available balance.
// Classify the individual leg identically for filtering and display.
const statementActivity = `CASE WHEN v.action='hold' THEN 'held' WHEN v.action='release' THEN 'released'
    WHEN v.action='consume' AND e.balance_part='held' THEN 'consumed' ELSE 'posted' END`
const statementDeposit = `COALESCE(d.order_idx,b.quote_idx,t.quote_idx,w.quote_idx,'')`

// Only a committed credit voucher links a statement to the original deposit.
// Compare the quote owner with the credited account without returning the payer ID.
func (m *customUserAccountModel) ListEntries(ctx context.Context, userID int64, filter StatementFilter, before int64, limit int) ([]StatementEntry, error) {
	query := `SELECT e.id,e.voucher_id,v.business_type,v.business_id,` + statementDeposit + ` AS deposit_order_idx,
        ` + statementActivity + ` AS activity,
		COALESCE(q.snapshot_json->>'$.AssetID','') AS deposit_asset_id, COALESCE(q.user_id=a.user_id,0) AS deposit_self_funded,
		COALESCE(peer.nickname,'') AS counterparty_nickname, COALESCE(completion.task_title,'') AS task_title,
        COALESCE(o.share_token,'') AS merchant_order_token, v.action,a.kind,e.unit,e.side,e.amount,e.balance_after,e.balance_part,v.created_at
		FROM user_account a JOIN ledger_entry e ON e.account_id=a.id JOIN ledger_voucher v ON v.id=e.voucher_id
        LEFT JOIN transfer_order x ON v.business_type='transfer' AND x.id=v.business_id AND x.voucher_id=v.id
            AND a.user_id IN (x.sender_id,x.recipient_id)
        LEFT JOIN user peer ON peer.id=IF(x.sender_id=a.user_id,x.recipient_id,x.sender_id)
        LEFT JOIN reward_grant g ON v.business_type='reward' AND g.id=v.business_id AND g.voucher_id=v.id AND g.user_id=a.user_id
        LEFT JOIN task_completion completion ON completion.id=g.completion_id
        LEFT JOIN sol_deposit_order d ON d.credit_voucher_id=v.id LEFT JOIN base_deposit_order b ON b.credit_voucher_id=v.id
        LEFT JOIN tron_deposit_order t ON t.credit_voucher_id=v.id LEFT JOIN ton_deposit_order w ON w.credit_voucher_id=v.id
		LEFT JOIN merchant_balance_refund r ON r.voucher_id=v.id
        LEFT JOIN merchant_balance_payment p ON p.voucher_id=COALESCE(v.original_voucher_id,v.id) AND p.payer_id=a.user_id
          AND (p.voucher_id=v.id OR r.order_id=p.id)
        LEFT JOIN merchant_sol_refund sr ON sr.voucher_id=v.id AND sr.combined_attempt_id IS NOT NULL
        LEFT JOIN merchant_base_refund br ON br.voucher_id=v.id AND br.combined_base_id IS NOT NULL
        LEFT JOIN merchant_combined_base_quote bc ON bc.id=br.combined_base_id AND bc.order_id=br.order_id AND bc.payer_id=a.user_id
        LEFT JOIN merchant_ton_refund tr ON tr.voucher_id=v.id AND tr.combined_ton_id IS NOT NULL
        LEFT JOIN merchant_ton_fee_quote tc ON tc.id=tr.combined_ton_id AND tc.order_id=tr.order_id AND tc.payer_id=a.user_id
        LEFT JOIN merchant_order o ON o.id=COALESCE(p.id,sr.order_id,bc.order_id,tc.order_id) AND (p.id IS NOT NULL OR o.sol_payer_id=a.user_id OR bc.id IS NOT NULL OR tc.id IS NOT NULL)
		LEFT JOIN deposit_quote_confirmation q ON q.quote_idx=COALESCE(d.quote_idx,b.quote_idx,t.quote_idx,w.quote_idx)
		WHERE a.user_id=? AND NOT(e.balance_part='held' AND v.action IN ('hold','release'))`
	args := []any{userID}
	if filter.Kind != "" {
		query += " AND a.kind=?"
		args = append(args, filter.Kind)
	}
	if filter.Activity != "" {
		query += " AND " + statementActivity + "=?"
		args = append(args, filter.Activity)
	}
	if filter.DepositOrderIdx != "" {
		query += " AND " + statementDeposit + "=?"
		args = append(args, filter.DepositOrderIdx)
	} else if filter.BusinessIDs != nil {
		if len(filter.BusinessIDs) == 0 {
			return []StatementEntry{}, nil
		}
		// Never match a hidden internal ID in place of a public deposit order number.
		query += " AND " + statementDeposit + "='' AND (v.business_type,v.business_id) IN (" +
			strings.TrimSuffix(strings.Repeat("(?,?),", len(filter.BusinessIDs)), ",") + ")"
		for business, id := range filter.BusinessIDs {
			args = append(args, business, id)
		}
	}
	if before > 0 {
		query += " AND e.id<?"
		args = append(args, before)
	}
	query += " ORDER BY e.id DESC LIMIT ?"
	args = append(args, limit)
	rows := make([]StatementEntry, 0)
	if err := m.conn.QueryRowsCtx(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	if err := m.linkCombinedReturns(ctx, userID, rows); err != nil {
		return nil, err
	}
	return rows, nil
}
