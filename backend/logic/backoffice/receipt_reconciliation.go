package backoffice

import (
	"context"
	"math"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainsend"
	"github.com/shopspring/decimal"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	ReceiptIssues   = "issues"
	ReceiptPending  = "pending"
	ReceiptExternal = "external"
	ReceiptInternal = "internal"
	ReceiptManaged  = "managed"

	ReceiptDuplicate       = "duplicate"
	ReceiptRequestMismatch = "request"
	ReceiptPairMismatch    = "pair"
	ReceiptRefundMismatch  = "refund"
	ReceiptAmountMismatch  = "amount"
)

type ReceiptUnit struct {
	Network  string `db:"network"`
	AssetID  string `db:"asset_id"`
	Mint     string `db:"mint"`
	Decimals int64  `db:"decimals"`
}

// Quantities are integer atoms. Reserved is a subset of Pending.
type ReceiptAmounts struct {
	Received, Allocated, Refunded, Charged, Pending, Reserved, Difference decimal.Decimal
}

type ReceiptTotal struct {
	ReceiptUnit
	External               ReceiptAmounts
	Internal, Managed      decimal.Decimal
	EventCount, IssueCount int64
}

type ReceiptLine struct {
	ReceiptUnit
	EventIdx, RequestIdx, PartnerIdx string
	Signature, EventKind, Source     string
	Position                         int64
	Amounts                          ReceiptAmounts
	Issues                           []string
	CanReview                        bool
}

type ReceiptReport struct {
	AsOf              time.Time
	Totals            []ReceiptTotal
	Items             []ReceiptLine
	Count, IssueCount int64
	HasMore           bool
}

type receiptFacts struct {
	ReceiptUnit
	EventID        int64           `db:"event_id"`
	Signature      string          `db:"signature"`
	EventKind      string          `db:"event_kind"`
	Position       int64           `db:"instruction_index"`
	Received       decimal.Decimal `db:"amount_atoms"`
	InternalMove   bool            `db:"internal_move"`
	InternalSender bool            `db:"internal_sender"`
	Dedicated      bool            `db:"dedicated"`
	PlatformPayout bool            `db:"platform_payout"`
	Outstanding    bool            `db:"outstanding"`
	Matched        bool            `db:"matched"`
	RequestID      int64           `db:"request_id"`
	Expected       decimal.Decimal `db:"expected"`
	RequestOK      bool            `db:"request_ok"`
	PartnerID      int64           `db:"partner_id"`
	PartnerAtoms   decimal.Decimal `db:"partner_atoms"`
	SecondPart     bool            `db:"second_part"`
	FirstPart      bool            `db:"first_part"`
	PairOK         bool            `db:"pair_ok"`
	Whole          bool            `db:"whole"`
	Excess         decimal.Decimal `db:"excess"`
	ReturnCount    int64           `db:"return_count"`
	ReturnAsset    string          `db:"return_asset"`
	ReturnState    string          `db:"return_state"`
	Bearer         string          `db:"bearer"`
	Remaining      decimal.Decimal `db:"remaining"`
	Charged        decimal.Decimal `db:"charged"`
	Recovery       string          `db:"recovery"`
	PayoutID       int64           `db:"payout_id"`
	PayoutOK       bool            `db:"payout_ok"`
	Sent           decimal.Decimal `db:"sent"`
}

func (r receiptFacts) reconcile() ReceiptLine {
	line := ReceiptLine{ReceiptUnit: r.ReceiptUnit, Signature: r.Signature, EventKind: r.EventKind, Position: r.Position,
		Source: ReceiptExternal, Issues: []string{}}
	a := &line.Amounts
	a.Received = r.Received
	paired := r.FirstPart || r.SecondPart
	surplus := r.Excess.IsPositive()
	managed := r.Dedicated || r.PlatformPayout
	// A split retains its external liability if its payer is registered later.
	switch {
	case r.InternalMove:
		line.Source = ReceiptInternal
	case managed:
		line.Source = ReceiptManaged
	case r.InternalSender && !surplus:
		line.Source = ReceiptInternal
	}
	// A pair uses the first event as its only direct request binding.
	doubleMatch := r.SecondPart && (r.FirstPart || r.Matched)
	refundOverlap := (paired && surplus) || (r.Whole && r.Matched) || r.ReturnCount > 1
	if doubleMatch || refundOverlap || (line.Source != ReceiptExternal && r.RequestID != 0) {
		line.Issues = append(line.Issues, ReceiptDuplicate)
	}
	if (r.RequestID != 0 && !r.RequestOK) || (surplus && !r.Whole && !r.Matched) {
		line.Issues = append(line.Issues, ReceiptRequestMismatch)
	}
	switch {
	case paired:
		if !r.PairOK || !r.Received.Add(r.PartnerAtoms).Equal(r.Expected) {
			line.Issues = append(line.Issues, ReceiptPairMismatch)
		}
		// A confirmed pair allocates each event once, never the request total twice.
		a.Allocated = r.Received
	case r.Matched:
		a.Allocated = r.Expected
	}
	if surplus {
		a.Pending, a.Charged = r.Remaining, r.Charged
		final := r.ReturnState == SurplusReturned || r.ReturnState == SurplusResidual
		confirmed := r.Recovery == chainsend.RecoveryConfirmed
		// Derive sent quantity from the verified payout, not the remainder.
		if confirmed && r.PayoutOK {
			a.Refunded = r.Sent
		}
		wrongAsset := r.ReturnCount > 0 && r.ReturnAsset != r.AssetID
		wrongPayout := final != confirmed || (confirmed && (!r.PayoutOK || !r.Sent.IsPositive()))
		wrongCharge := r.Bearer == SurplusPlatform && !r.Charged.IsZero()
		wrongState := final && (r.ReturnState == SurplusReturned) != r.Remaining.IsZero()
		if wrongAsset || wrongPayout || wrongCharge || wrongState || !a.Refunded.Add(a.Pending).Add(a.Charged).Equal(r.Excess) {
			line.Issues = append(line.Issues, ReceiptRefundMismatch)
		}
		if !final && (r.Whole || r.ReturnCount > 0) {
			a.Reserved = a.Pending
		}
	} else if line.Source == ReceiptExternal && !r.Matched && !paired {
		a.Pending = a.Received
	}
	if line.Source == ReceiptExternal {
		a.Difference = a.Received.Sub(a.Allocated).Sub(a.Refunded).Sub(a.Charged).Sub(a.Pending)
		if !a.Difference.IsZero() {
			line.Issues = append(line.Issues, ReceiptAmountMismatch)
		}
	}
	// Follow the P06 pending queue. A treasury move is displayed as internal
	// but still excluded from the queue as a platform payout.
	line.CanReview = !r.SecondPart && r.Outstanding && (surplus || !managed)
	return line
}

func (line ReceiptLine) matches(scope string) bool {
	switch scope {
	case ReconcileAll:
		return true
	case ReceiptIssues:
		return len(line.Issues) > 0
	case ReceiptPending:
		return line.Amounts.Pending.IsPositive()
	default:
		return line.Source == scope
	}
}

func (t *ReceiptTotal) add(line ReceiptLine) {
	t.EventCount++
	if len(line.Issues) > 0 {
		t.IssueCount++
	}
	a := line.Amounts
	switch line.Source {
	case ReceiptInternal:
		t.Internal = t.Internal.Add(a.Received)
	case ReceiptManaged:
		t.Managed = t.Managed.Add(a.Received)
	default:
		x := &t.External
		x.Received = x.Received.Add(a.Received)
		x.Allocated = x.Allocated.Add(a.Allocated)
		x.Refunded = x.Refunded.Add(a.Refunded)
		x.Charged = x.Charged.Add(a.Charged)
		x.Pending = x.Pending.Add(a.Pending)
		x.Reserved = x.Reserved.Add(a.Reserved)
		x.Difference = x.Difference.Add(a.Difference)
	}
}

// Read a consistent snapshot in bounded batches. Totals and issue counts always
// cover all registered receipts, independently of the selected detail page.
func (s *Service) AdminReceiptReconciliation(ctx context.Context, actor Actor, scope string, page int64) (ReceiptReport, error) {
	if err := s.authorizeReconciliation(ctx, actor, page); err != nil {
		return ReceiptReport{}, err
	}
	switch scope {
	case ReconcileAll, ReceiptIssues, ReceiptPending, ReceiptInternal, ReceiptManaged:
	default:
		return ReceiptReport{}, apperror.New(apperror.InvalidArgument, nil)
	}
	const batch = 500
	cursor := int64(math.MaxInt64)
	offset := (page - 1) * PageSize
	report := ReceiptReport{AsOf: time.Now().UTC()}
	units := make(map[ReceiptUnit]int)
	err := s.tx.TransactCtx(ctx, func(ctx context.Context, tx sqlx.Session) error {
		for {
			var rows []receiptFacts
			if err := tx.QueryRowsCtx(ctx, &rows, receiptReconciliationSQL, cursor, batch); err != nil {
				return err
			}
			for _, r := range rows {
				cursor = r.EventID - 1
				line := r.reconcile()
				k, ok := units[r.ReceiptUnit]
				if !ok {
					k = len(report.Totals)
					units[r.ReceiptUnit] = k
					report.Totals = append(report.Totals, ReceiptTotal{ReceiptUnit: r.ReceiptUnit})
				}
				report.Totals[k].add(line)
				if len(line.Issues) > 0 {
					report.IssueCount++
				}
				if !line.matches(scope) {
					continue
				}
				report.Count++
				if report.Count <= offset || len(report.Items) >= PageSize {
					continue
				}
				var err error
				if line.EventIdx, err = s.Idx(TransferEventRealm, r.EventID); err != nil {
					return err
				}
				if line.RequestIdx, err = s.Idx(ReceiveRequestRealm, r.RequestID); err != nil {
					return err
				}
				if line.PartnerIdx, err = s.Idx(TransferEventRealm, r.PartnerID); err != nil {
					return err
				}
				report.Items = append(report.Items, line)
			}
			if len(rows) < batch {
				return nil
			}
		}
	})
	if err != nil {
		return ReceiptReport{}, err
	}
	report.HasMore = report.Count > offset+int64(len(report.Items))
	return report, nil
}
