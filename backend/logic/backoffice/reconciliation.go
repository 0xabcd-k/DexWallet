package backoffice

import (
	"context"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
)

const (
	ReconcileAll      = "all"
	ReconcileUser     = "user"
	ReconcileMerchant = "merchant"
	ReconcileDocument = "document"
	ReconcileVoucher  = "voucher"

	ReconcileAvailable      = "user_available"
	ReconcileHeld           = "user_held"
	ReconcileHolds          = "user_holds"
	ReconcileReward         = "reward"
	ReconcilePayable        = "payable"
	ReconcileRefundHeld     = "refund_held"
	ReconcileSettlementHeld = "settlement_held"
	ReconcilePayment        = "payment"
	ReconcileBalanceRefund  = "balance_refund"
	ReconcileSolRefund      = "sol_refund"
	ReconcileBaseRefund     = "base_refund"
	ReconcileTONRefund      = "ton_refund"
	ReconcileSettlement     = "settlement"
	ReconcileUnassigned     = "unassigned"

	VoucherRealm Realm = "ledger_voucher"
)

var reconciliationRealms = map[string]Realm{
	ReconcileAvailable: Product, ReconcileHeld: Product, ReconcileHolds: Product, ReconcileReward: Product,
	ReconcilePayable: MerchantProfile, ReconcileRefundHeld: MerchantProfile, ReconcileSettlementHeld: MerchantProfile,
	ReconcilePayment: OrderRealm, ReconcileBalanceRefund: RefundRealm, ReconcileSolRefund: SolRefundRealm,
	ReconcileBaseRefund: BaseRefundRealm, ReconcileTONRefund: TONRefundRealm, ReconcileSettlement: SolSettlementRealm,
	ReconcileVoucher: VoucherRealm, ReconcileUnassigned: VoucherRealm,
}

func (s *Service) ReconciliationIdx(kind string, id int64) (string, error) {
	return s.Idx(reconciliationRealms[kind], id)
}

type ReconciliationTotals struct {
	AsOf           time.Time       `db:"as_of"`
	Available      decimal.Decimal `db:"available_usd"`
	Held           decimal.Decimal `db:"held_usd"`
	Reward         decimal.Decimal `db:"reward_usd"`
	Payable        decimal.Decimal `db:"payable_usd"`
	RefundHeld     decimal.Decimal `db:"refund_usd"`
	SettlementHeld decimal.Decimal `db:"settlement_usd"`
	User           int64           `db:"user_count"`
	Merchant       int64           `db:"merchant_count"`
	Document       int64           `db:"document_count"`
	Voucher        int64           `db:"voucher_count"`
}

type Discrepancy struct {
	Kind             string          `db:"kind"`
	OrderNo          string          `db:"order_no"`
	Recorded         decimal.Decimal `db:"recorded"`
	Expected         decimal.Decimal `db:"expected"`
	Idx, MerchantIdx string          `db:"-"`
}

func (s *Service) authorizeReconciliation(ctx context.Context, a Actor, page int64) error {
	if a.Realm != Admin {
		return apperror.New(apperror.PermissionDenied, nil)
	}
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return err
	}
	if page < 1 || page > 1000000 {
		return apperror.New(apperror.InvalidArgument, nil)
	}
	return nil
}

func (s *Service) AdminReconciliation(ctx context.Context, a Actor, scope string, page int64) (totals ReconciliationTotals, items []Discrepancy, err error) {
	if err = s.authorizeReconciliation(ctx, a, page); err != nil {
		return
	}
	switch scope {
	case ReconcileAll, ReconcileUser, ReconcileMerchant, ReconcileDocument, ReconcileVoucher:
	default:
		return totals, nil, apperror.New(apperror.InvalidArgument, nil)
	}
	var rows []struct {
		ReconciliationTotals
		Discrepancy
		RefID      int64 `db:"ref_id"`
		MerchantID int64 `db:"merchant_id"`
	}
	err = s.store.conn.QueryRowsCtx(ctx, &rows, reconciliationSQL, scope, scope, PageSize, (page-1)*PageSize)
	if err != nil {
		return
	}
	for _, r := range rows {
		totals = r.ReconciliationTotals
		if r.Kind == "" {
			continue
		}
		if r.Idx, err = s.ReconciliationIdx(r.Kind, r.RefID); err != nil {
			return
		}
		if r.MerchantIdx, err = s.Idx(MerchantProfile, r.MerchantID); err != nil {
			return
		}
		items = append(items, r.Discrepancy)
	}
	return
}

type ReconciliationLine struct {
	DepositOrderIdx string          `db:"deposit_order_idx"`
	BusinessType    string          `db:"business_type"`
	BusinessID      int64           `db:"business_id"`
	VoucherID       int64           `db:"voucher_id"`
	OrderNo         string          `db:"order_no"`
	Action          string          `db:"action"`
	Amount          decimal.Decimal `db:"amount"`
	Account         string          `db:"account"`
	UserID          int64           `db:"user_id"`
	At              time.Time       `db:"occurred_at"`
}

// Signs are credit-positive. An active reservation is positive irrespective
// of the side of its original posting. Never infer a culprit from the last entry.
const ledgerEvidence = `SELECT v.business_type,v.business_id,v.id voucher_id,COALESCE(o.order_no,'') order_no,
 v.action,` + signedUSD + ` amount,IF(e.account_id IS NULL,e.system_code,CONCAT(u.kind,'/',e.balance_part)) account,
 COALESCE(u.user_id,0) user_id,v.created_at occurred_at,
 CASE WHEN v.business_type='` + string(account.BusinessDeposit) + `' THEN COALESCE(
    (SELECT order_idx FROM sol_deposit_order WHERE credit_voucher_id=v.id),
    (SELECT quote_idx FROM base_deposit_order WHERE credit_voucher_id=v.id),
    (SELECT quote_idx FROM tron_deposit_order WHERE credit_voucher_id=v.id),
    (SELECT quote_idx FROM ton_deposit_order WHERE credit_voucher_id=v.id),'')
 ELSE '' END deposit_order_idx
 FROM ledger_entry e JOIN ledger_voucher v ON v.id=e.voucher_id
 LEFT JOIN user_account u ON u.id=e.account_id
 LEFT JOIN merchant_order o ON v.business_type='` + string(account.BusinessPayment) + `' AND o.id=v.business_id `

func evidenceQuery(kind string, id int64) (string, []any) {
	switch kind {
	case ReconcileHolds:
		return `SELECT h.business_type,h.business_id,h.hold_voucher_id voucher_id,'' order_no,'' deposit_order_idx,h.status action,h.amount,
 u.kind account,u.user_id,h.created_at occurred_at FROM account_hold h JOIN user_account u ON u.id=h.account_id
 WHERE u.user_id=? AND u.kind=? AND h.status=? ORDER BY h.id DESC`, []any{id, am.KindUSD, am.HoldHeld}
	case ReconcileRefundHeld, ReconcileSettlementHeld:
		return merchantDocumentsSQL + ` SELECT kind business_type,ref_id business_id,0 voucher_id,order_no,'' deposit_order_idx,state action,
 reserved amount,'' account,0 user_id,started_at occurred_at FROM documents
 WHERE merchant_id=? AND reserved>0 AND (kind=?)=? ORDER BY started_at DESC,kind,ref_id DESC`, []any{id, ReconcileSettlement, kind == ReconcileSettlementHeld}
	}
	const recent = ` ORDER BY e.id DESC`
	const usd = ` WHERE e.unit='` + am.UnitUSD + `' AND `
	switch kind {
	case ReconcileAvailable, ReconcileReward, ReconcileHeld:
		asset, part := am.KindUSD, am.BalanceAvailable
		if kind == ReconcileReward {
			asset = am.KindRewardUSD
		}
		if kind == ReconcileHeld {
			part = am.BalanceHeld
		}
		return ledgerEvidence + usd + `u.user_id=? AND u.kind=? AND e.balance_part=?` + recent, []any{id, asset, part}
	case ReconcileVoucher, ReconcileUnassigned:
		return ledgerEvidence + usd + `v.id=?` + recent, []any{id}
	case ReconcilePayable:
		return payableLinksSQL + ledgerEvidence + ` JOIN links l ON l.voucher_id=v.id JOIN documents d ON d.kind=l.kind AND d.ref_id=l.ref_id` +
			usd + `d.merchant_id=? AND e.system_code=?` + recent, []any{id, account.SystemMerchantPayable}
	default:
		return payableLinksSQL + ledgerEvidence + ` JOIN links l ON l.voucher_id=v.id` + usd + `l.kind=? AND l.ref_id=?` + recent, []any{kind, id}
	}
}

func (s *Service) AdminReconciliationEvidence(ctx context.Context, a Actor, kind, idx string, page int64) ([]ReconciliationLine, bool, error) {
	if err := s.authorizeReconciliation(ctx, a, page); err != nil {
		return nil, false, err
	}
	realm, ok := reconciliationRealms[kind]
	if !ok {
		return nil, false, apperror.New(apperror.InvalidArgument, nil)
	}
	id, err := s.Decode(realm, idx)
	if err != nil {
		return nil, false, apperror.New(apperror.InvalidArgument, err)
	}
	q, args := evidenceQuery(kind, id)
	var rows []ReconciliationLine
	if err = s.store.conn.QueryRowsCtx(ctx, &rows, q+" LIMIT ? OFFSET ?", append(args, PageSize+1, (page-1)*PageSize)...); err != nil {
		return nil, false, err
	}
	if len(rows) > PageSize {
		return rows[:PageSize], true, nil
	}
	return rows, false, nil
}
