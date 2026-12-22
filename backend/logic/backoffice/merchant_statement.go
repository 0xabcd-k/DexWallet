package backoffice

import (
	"context"
	"errors"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/shopspring/decimal"
)

const (
	StatementPage        = "page"
	StatementExport      = "export"
	StatementExportLimit = 1000
	StatementReady       = "ready"
	StatementTooMany     = "too_many"
	StatementAll         = "all"
	StatementPayment     = "payment"
	StatementRefund      = "refund"
	StatementSettlement  = "settlement"

	StatementRefundHold        = "refund_hold"
	StatementRefundIncrease    = "refund_increase"
	StatementRefundRelease     = "refund_release"
	StatementRefundDebit       = "refund_debit"
	StatementSettlementHold    = "settlement_hold"
	StatementSettlementRelease = "settlement_release"
	StatementSettlementDebit   = "settlement_debit"
	StatementSettlementFee     = "settlement_fee"
)

type StatementFilter struct {
	Mode, View                               string
	Page                                     int64
	FromDate, ToDate, OrderNo, SettlementIdx string
}

type StatementItem struct {
	At                                  time.Time
	Kind                                string
	Realm                               Realm
	ReferenceID                         int64
	OrderNo                             string
	Payable, RefundHeld, SettlementHeld decimal.Decimal
}

func (item StatementItem) Available() decimal.Decimal {
	return item.Payable.Sub(item.RefundHeld).Sub(item.SettlementHeld)
}

type StatementResult struct {
	State   string
	Limit   int64
	HasMore bool
	Items   []StatementItem
}

type statementRow struct {
	At          time.Time       `db:"occurred_at"`
	Kind        string          `db:"kind"`
	Realm       Realm           `db:"realm"`
	ReferenceID int64           `db:"ref_id"`
	OrderNo     string          `db:"order_no"`
	Amount      decimal.Decimal `db:"amount"`
	Held        decimal.Decimal `db:"held"`
	CapAtoms    decimal.Decimal `db:"cap_atoms"`
	Funding     int64           `db:"funding"`
	Rate        string          `db:"rate"`
}

// Initial Base and TON caps and subsequent increases use the original
// quote's decimal rate. The latest total cap does not belong to every attempt.
func (r statementRow) item() (StatementItem, error) {
	item := StatementItem{At: r.At, Kind: r.Kind, Realm: r.Realm, ReferenceID: r.ReferenceID, OrderNo: r.OrderNo}
	switch r.Kind {
	case StatementPayment:
		item.Payable = r.Amount
	case StatementRefundHold, StatementRefundIncrease:
		item.RefundHeld = r.Held
		if r.Realm == BaseRefundRealm || r.Realm == TONRefundRealm {
			rate, err := decimal.NewFromString(r.Rate)
			if err != nil || !rate.IsPositive() {
				return item, errors.New("missing merchant refund statement rate")
			}
			var capUSD decimal.Decimal
			if r.Realm == BaseRefundRealm {
				capUSD = baseFeeUSD(r.CapAtoms, rate)
			} else {
				capUSD = tonRefundFeeUSD(r.CapAtoms.IntPart(), r.Funding, rate)
			}
			if r.Kind == StatementRefundIncrease {
				capUSD = capUSD.Neg()
			}
			item.RefundHeld = item.RefundHeld.Add(capUSD)
		}
		if item.RefundHeld.IsNegative() {
			return item, errors.New("negative merchant refund reservation")
		}
	case StatementRefundRelease, StatementRefundDebit:
		item.Payable = r.Amount.Neg()
		item.RefundHeld = r.Held.Neg()
	case StatementSettlementHold:
		item.SettlementHeld = r.Held
	case StatementSettlementRelease:
		item.SettlementHeld = r.Held.Neg()
	case StatementSettlementDebit, StatementSettlementFee:
		item.Payable = r.Amount.Neg()
		item.SettlementHeld = item.Payable
	default:
		return item, errors.New("unknown merchant statement event")
	}
	return item, nil
}

func (s *Service) OwnMerchantStatement(ctx context.Context, actor Actor, f StatementFilter) (result StatementResult, err error) {
	profile, err := s.OwnOnboarding(ctx, actor)
	if err != nil {
		return result, err
	}
	if profile.MerchantID == 0 || (profile.State != Active && profile.State != Paused) {
		return result, apperror.New(apperror.PermissionDenied, nil)
	}
	invalid := apperror.New(apperror.InvalidArgument, nil)
	if !validMerchantDates(f.FromDate, f.ToDate) || f.OrderNo != "" && !orderNumber.MatchString(f.OrderNo) || f.Page < 1 || f.Page > 1000000 {
		return result, invalid
	}
	var settlementID int64
	if f.SettlementIdx != "" {
		settlementID, err = s.Decode(SolSettlementRealm, f.SettlementIdx)
		if err != nil || settlementID <= 0 {
			return result, invalid
		}
	}
	var offset int64
	switch f.Mode {
	case StatementPage:
		result.Limit = PageSize
		offset = (f.Page - 1) * PageSize
	case StatementExport:
		result.Limit = StatementExportLimit
	default:
		return result, invalid
	}

	query := statementSQL
	args := []any{profile.MerchantID, OrderPaid, f.OrderNo, f.OrderNo, profile.MerchantID, settlementID, settlementID,
		account.SystemMerchantPayable, account.ActionPost, actionApplyRefund, RefundRealm, ResultSuccess, RefundPending}
	switch f.View {
	case StatementAll:
	case StatementPayment:
		query += " AND realm=?"
		args = append(args, PaymentRealm)
	case StatementRefund:
		query += " AND realm NOT IN (?,?)"
		args = append(args, PaymentRealm, SolSettlementRealm)
	case StatementSettlement:
		query += " AND realm=?"
		args = append(args, SolSettlementRealm)
	default:
		return result, invalid
	}
	if f.SettlementIdx != "" {
		query += " AND realm=?"
		args = append(args, SolSettlementRealm)
	}
	if f.OrderNo != "" {
		query += " AND realm<>?"
		args = append(args, SolSettlementRealm)
	}
	if f.FromDate != "" {
		query += " AND occurred_at>=?"
		args = append(args, f.FromDate)
	}
	if f.ToDate != "" {
		query += " AND occurred_at<=?"
		args = append(args, f.ToDate+" 23:59:59.999999")
	}
	query += " ORDER BY occurred_at DESC,realm,ref_id DESC,seq DESC,kind LIMIT ? OFFSET ?"
	var rows []statementRow
	if err = s.store.conn.QueryRowsCtx(ctx, &rows, query, append(args, result.Limit+1, offset)...); err != nil {
		return result, err
	}
	result.State = StatementReady
	if int64(len(rows)) > result.Limit {
		if f.Mode == StatementExport {
			result.State = StatementTooMany
			return result, nil
		}
		result.HasMore = true
		rows = rows[:result.Limit]
	}
	for _, row := range rows {
		item, e := row.item()
		if e != nil {
			return result, e
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

// Keep the whole statement in one database snapshot. Reservations come
// from accepted business actions, debits and credits from posted entries.
// A balance refund may have waited for funds before its first successful hold.
const statementSQL = `WITH orders AS (
    SELECT id,order_no FROM merchant_order WHERE merchant_id=? AND state=? AND (?='' OR order_no=?)
), settlements AS (
    SELECT id,submitted_at,amount_usd,state,reviewed_at,closed_at,charged_usd
    FROM merchant_sol_settlement WHERE merchant_id=? AND submitted_at IS NOT NULL AND (?=0 OR id=?)
), postings AS (
    SELECT v.id,v.business_id,v.business_type,v.created_at,e.amount,e.side
    FROM ledger_voucher v JOIN ledger_entry e ON e.voucher_id=v.id
    WHERE e.system_code=? AND v.action=?
), refunds (realm,id,order_no,state,reserved_at,reviewed_at,voucher_id,initial_usd,held,cap_atoms,funding,rate) AS (
    SELECT '` + string(RefundRealm) + `',r.id,o.order_no,r.state,a.created_at,r.reviewed_at,r.voucher_id,r.amount_usd,r.amount_usd,0,0,''
    FROM orders o JOIN merchant_balance_refund r ON r.order_id=o.id
    JOIN backoffice_audit a ON a.target_id=r.id AND a.action=? AND a.target_realm=? AND a.result=? AND a.after_value=?
    UNION ALL
    SELECT '` + string(SolRefundRealm) + `',r.id,o.order_no,r.state,r.submitted_at,r.reviewed_at,r.voucher_id,
        r.balance_usd+r.principal_usd+r.fee_cap_usd+r.funding_cap_usd-COALESCE(
           (SELECT SUM(f.cap_usd-f.previous_usd+f.funding_cap_usd-f.previous_funding_usd)
            FROM merchant_sol_refund_fee f WHERE f.refund_id=r.id AND f.authorized_at IS NOT NULL),0),
        r.balance_usd+r.principal_usd+r.fee_cap_usd+r.funding_cap_usd,0,0,''
    FROM orders o JOIN merchant_sol_refund r ON r.order_id=o.id WHERE r.submitted_at IS NOT NULL
    UNION ALL
    SELECT '` + string(BaseRefundRealm) + `',r.id,o.order_no,r.state,r.submitted_at,r.reviewed_at,r.voucher_id,
        r.balance_usd+r.principal_usd,r.balance_usd+r.principal_usd+r.fee_cap_usd,r.original_cap_wei,0,r.usd_per_eth
    FROM orders o JOIN merchant_base_refund r ON r.order_id=o.id WHERE r.submitted_at IS NOT NULL
    UNION ALL
    SELECT '` + string(TONRefundRealm) + `',r.id,o.order_no,r.state,r.submitted_at,r.reviewed_at,r.voucher_id,
        r.balance_usd+r.principal_usd,r.balance_usd+r.principal_usd+r.fee_cap_usd,r.original_cap_nano,r.original_funding_nano,r.usd_per_ton
    FROM orders o JOIN merchant_ton_refund r ON r.order_id=o.id WHERE r.submitted_at IS NOT NULL
), settlement_vouchers (settlement_id,voucher_id) AS (
    SELECT s.id,a.voucher_id FROM settlements s JOIN merchant_sol_settlement_attempt a ON a.settlement_id=s.id
    UNION ALL SELECT s.id,a.voucher_id FROM settlements s JOIN merchant_base_settlement_attempt a ON a.settlement_id=s.id
    UNION ALL SELECT s.id,a.voucher_id FROM settlements s JOIN merchant_nile_settlement_attempt a ON a.settlement_id=s.id
    UNION ALL SELECT s.id,a.voucher_id FROM settlements s JOIN merchant_ton_settlement_attempt a ON a.settlement_id=s.id
), changes (occurred_at,kind,realm,ref_id,order_no,amount,held,cap_atoms,funding,rate,seq) AS (
    SELECT v.created_at,'` + StatementPayment + `','` + string(PaymentRealm) + `',o.id,o.order_no,v.amount,0,0,0,'',v.id
    FROM orders o JOIN postings v ON v.business_type='` + string(account.BusinessPayment) + `' AND v.business_id=o.id AND v.side='` + string(account.SideCredit) + `'
    UNION ALL
    SELECT reserved_at,'` + StatementRefundHold + `',realm,id,order_no,0,initial_usd,cap_atoms,funding,rate,0 FROM refunds
    UNION ALL
    SELECT f.authorized_at,'` + StatementRefundIncrease + `',r.realm,r.id,r.order_no,0,
        f.cap_usd-f.previous_usd+f.funding_cap_usd-f.previous_funding_usd,0,0,'',f.id
    FROM refunds r JOIN merchant_sol_refund_fee f ON f.refund_id=r.id AND r.realm='` + string(SolRefundRealm) + `'
    WHERE f.authorized_at IS NOT NULL
    UNION ALL
    SELECT f.authorized_at,'` + StatementRefundIncrease + `',r.realm,r.id,r.order_no,0,f.cap_usd,f.previous_wei,0,r.rate,f.id
    FROM refunds r JOIN merchant_base_refund_fee f ON f.refund_id=r.id AND r.realm='` + string(BaseRefundRealm) + `'
    WHERE f.authorized_at IS NOT NULL
    UNION ALL
    SELECT f.authorized_at,'` + StatementRefundIncrease + `',r.realm,r.id,r.order_no,0,f.cap_usd,f.previous_nano,f.previous_funding_nano,r.rate,f.id
    FROM refunds r JOIN merchant_ton_refund_fee f ON f.refund_id=r.id AND r.realm='` + string(TONRefundRealm) + `'
    WHERE f.authorized_at IS NOT NULL
    UNION ALL
    SELECT reviewed_at,'` + StatementRefundRelease + `',realm,id,order_no,0,held,0,0,'',0
    FROM refunds WHERE state='` + RefundRejected + `'
    UNION ALL
    SELECT v.created_at,'` + StatementRefundDebit + `',r.realm,r.id,r.order_no,v.amount,r.held,0,0,'',v.id
    FROM refunds r JOIN postings v ON v.id=r.voucher_id AND v.side='` + string(account.SideDebit) + `'
    UNION ALL
    SELECT submitted_at,'` + StatementSettlementHold + `','` + string(SolSettlementRealm) + `',id,'',0,amount_usd,0,0,'',0 FROM settlements
    UNION ALL
    SELECT v.created_at,IF(v.business_type IN ('` + string(account.BusinessMerchantSolFee) + `','` + string(account.BusinessMerchantBaseFee) + `',
        '` + string(account.BusinessMerchantNileFee) + `','` + string(account.BusinessMerchantTONFee) + `'),'` + StatementSettlementFee + `','` + StatementSettlementDebit + `'),
        '` + string(SolSettlementRealm) + `',a.settlement_id,'',v.amount,0,0,0,'',v.id
    FROM settlement_vouchers a JOIN postings v ON v.id=a.voucher_id AND v.side='` + string(account.SideDebit) + `'
    UNION ALL
    SELECT COALESCE(closed_at,reviewed_at),'` + StatementSettlementRelease + `','` + string(SolSettlementRealm) + `',id,'',0,amount_usd-charged_usd,0,0,'',0
    FROM settlements WHERE (closed_at IS NOT NULL OR state='` + SettlementRejected + `') AND amount_usd>charged_usd
)
SELECT occurred_at,kind,realm,ref_id,order_no,amount,held,cap_atoms,funding,rate
FROM changes WHERE occurred_at IS NOT NULL`
