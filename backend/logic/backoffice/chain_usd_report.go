package backoffice

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/account"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const creditBatch = 250

type creditEntries struct {
	deposits, payments map[int64][]creditEntry
}

func readCreditEntries(ctx context.Context, tx sqlx.Session, rail creditRail, ids, orders []any) (creditEntries, error) {
	entries := creditEntries{make(map[int64][]creditEntry), make(map[int64][]creditEntry)}
	var filters []string
	var args []any
	if len(ids) > 0 {
		filters = append(filters, "(v.business_type=? AND v.action IN "+rail.depositActions()+" AND v.business_id IN (?"+strings.Repeat(",?", len(ids)-1)+"))")
		args = append(args, account.BusinessDeposit)
		args = append(args, ids...)
	}
	if len(orders) > 0 {
		filters = append(filters, "(v.business_type=? AND v.action=? AND v.business_id IN (?"+strings.Repeat(",?", len(orders)-1)+"))")
		args = append(args, account.BusinessPayment, account.ActionPost)
		args = append(args, orders...)
	}
	if len(filters) == 0 {
		return entries, nil
	}
	var rows []creditEntry
	if err := tx.QueryRowsCtx(ctx, &rows, usdCreditEntries+"WHERE "+strings.Join(filters, " OR ")+" ORDER BY v.id,e.id", args...); err != nil {
		return entries, err
	}
	for _, e := range rows {
		dst := entries.deposits
		if e.Type == account.BusinessPayment {
			dst = entries.payments
		}
		dst[e.ID] = append(dst[e.ID], e)
	}
	return entries, nil
}

func (s *Service) AdminChainUSD(ctx context.Context, actor Actor, scope string, page int64) (ChainUSDReport, error) {
	if err := s.authorizeReconciliation(ctx, actor, page); err != nil {
		return ChainUSDReport{}, err
	}
	switch scope {
	case ReceiptIssues, ReconcileAll, ChainUSDDeposit, ChainUSDMerchant:
	default:
		return ChainUSDReport{}, apperror.New(apperror.InvalidArgument, nil)
	}
	report := ChainUSDReport{AsOf: time.Now().UTC()}
	offset := (page - 1) * PageSize
	add := func(l ChainUSDLine) {
		if l.Kind == ChainUSDMerchant {
			report.Payments++
		} else {
			report.Deposits++
		}
		if len(l.Issues) > 0 {
			report.IssueCount++
		}
		if scope != ReconcileAll && scope != l.Kind && !(scope == ReceiptIssues && len(l.Issues) > 0) {
			return
		}
		report.Count++
		if report.Count > offset && report.Count <= offset+PageSize {
			report.Items = append(report.Items, l)
		}
	}
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		for _, rail := range creditRails {
			if err := s.scanCredits(ctx, tx, rail, add); err != nil {
				return err
			}
			if err := s.scanOrphanDeposits(ctx, tx, rail, add); err != nil {
				return err
			}
		}
		return s.scanMissingMerchantReceipts(ctx, tx, add)
	})
	if err != nil {
		return ChainUSDReport{}, err
	}
	report.HasMore = report.Count > offset+int64(len(report.Items))
	return report, nil
}

func (s *Service) scanCredits(ctx context.Context, tx sqlx.Session, rail creditRail, add func(ChainUSDLine)) error {
	query := rail.ordersSQL()
	cursor := int64(math.MaxInt64)
	for {
		var legs []creditLeg
		if err := tx.QueryRowsCtx(ctx, &legs, query, cursor, creditBatch, rail.network); err != nil {
			return err
		}
		var ids, orders []any
		for _, r := range legs {
			ids = append(ids, r.ID)
			if r.OrderID != 0 {
				orders = append(orders, r.OrderID)
			}
		}
		entries, err := readCreditEntries(ctx, tx, rail, ids, orders)
		if err != nil {
			return err
		}
		for _, r := range legs {
			cursor = r.ID - 1
			rows := entries.deposits[r.ID]
			if r.OrderID != 0 {
				rows = entries.payments[r.OrderID]
			}
			line, err := s.reconcileCredit(rail.network, r, rows)
			if err != nil {
				return err
			}
			if line.Kind == ChainUSDMerchant && len(entries.deposits[r.ID]) != 0 {
				line.issue(CreditDuplicate)
			}
			add(line)
		}
		if len(legs) < creditBatch {
			return nil
		}
	}
}

func (s *Service) scanOrphanDeposits(ctx context.Context, tx sqlx.Session, rail creditRail, add func(ChainUSDLine)) error {
	query := `SELECT v.business_id FROM ledger_voucher v LEFT JOIN ` + rail.table + ` o ON o.id=v.business_id
       WHERE v.business_id<=? AND v.business_type=? AND v.action IN ` + rail.depositActions() + ` AND o.id IS NULL
       GROUP BY v.business_id ORDER BY v.business_id DESC LIMIT ?`
	cursor := int64(math.MaxInt64)
	for {
		var ids []int64
		if err := tx.QueryRowsCtx(ctx, &ids, query, cursor, account.BusinessDeposit, creditBatch); err != nil {
			return err
		}
		keys := make([]any, len(ids))
		for i, id := range ids {
			keys[i] = id
		}
		entries, err := readCreditEntries(ctx, tx, rail, keys, nil)
		if err != nil {
			return err
		}
		for _, id := range ids {
			cursor = id - 1
			rows := entries.deposits[id]
			if len(rows) == 0 {
				continue
			}
			line := ChainUSDLine{Kind: ChainUSDDeposit, Network: rail.network, Issues: []string{CreditOrphan}}
			voucher := line.checkEntries(rows, rows[0].Action, 0)
			if line.VoucherIdx, err = s.Idx(VoucherRealm, voucher); err != nil {
				return err
			}
			add(line)
		}
		if len(ids) < creditBatch {
			return nil
		}
	}
}

func (s *Service) scanMissingMerchantReceipts(ctx context.Context, tx sqlx.Session, add func(ChainUSDLine)) error {
	cursor := int64(math.MaxInt64)
	for {
		var missing []struct {
			ID         int64           `db:"id"`
			MerchantID int64           `db:"merchant_id"`
			OrderNo    string          `db:"order_no"`
			Amount     decimal.Decimal `db:"amount_usd"`
			QuoteIdx   string          `db:"quote_idx"`
			Network    string          `db:"network"`
		}
		if err := tx.QueryRowsCtx(ctx, &missing, missingMerchantReceipts, cursor, creditBatch); err != nil {
			return err
		}
		keys := make([]any, len(missing))
		for i, m := range missing {
			keys[i] = m.ID
		}
		entries, err := readCreditEntries(ctx, tx, creditRail{}, nil, keys)
		if err != nil {
			return err
		}
		for _, m := range missing {
			cursor = m.ID - 1
			line := ChainUSDLine{Kind: ChainUSDMerchant, Network: m.Network, QuoteIdx: m.QuoteIdx, OrderNo: m.OrderNo,
				ExpectedUSD: m.Amount.StringFixed(2), Issues: []string{CreditReceiptMismatch}}
			if line.OrderIdx, err = s.Idx(OrderRealm, m.ID); err != nil {
				return err
			}
			if line.MerchantIdx, err = s.Idx(MerchantProfile, m.MerchantID); err != nil {
				return err
			}
			voucher := line.checkEntries(entries.payments[m.ID], account.ActionPost, 0)
			if voucher == 0 {
				line.issue(CreditMissing)
			}
			if line.VoucherIdx, err = s.Idx(VoucherRealm, voucher); err != nil {
				return err
			}
			add(line)
		}
		if len(missing) < creditBatch {
			return nil
		}
	}
}
