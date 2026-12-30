package account

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	model "github.com/0xabcd-k/DexWallet/backend/model/account"
	"github.com/shopspring/decimal"
)

// Keep these bounds aligned with AccountEntriesRequest in platform.api.
const DefaultEntryPageSize = 20
const MaxEntryPageSize = 100

const (
	DirectionIn    = "in"
	DirectionOut   = "out"
	ActivityPosted = "posted"
)

type EntryPage struct {
	Entries []model.StatementEntry
	NextID  int64
}

func (s *Service) Entries(ctx context.Context, userID int64, kind string, before int64, limit int) (EntryPage, error) {
	return s.FilteredEntries(ctx, userID, model.StatementFilter{Kind: kind}, before, limit)
}

var statementIdx = regexp.MustCompile(`^0[0-9]{16,19}$`)
var depositOrderIdx = regexp.MustCompile(`^[0-9a-f]{32}$`)

// A public idx is scoped to its business type. Resolve each namespace once.
// IDs constrain an already owner-scoped statement, never select its owner.
func StatementFilter(secret, kind, activity, idx string) (model.StatementFilter, error) {
	f := model.StatementFilter{Kind: kind, Activity: activity}
	switch {
	case idx == "":
		return f, nil
	case depositOrderIdx.MatchString(idx):
		f.DepositOrderIdx = idx
		return f, nil
	case !statementIdx.MatchString(idx):
		return f, apperror.New(apperror.InvalidArgument, fmt.Errorf("invalid business idx"))
	}
	f.BusinessIDs = make(map[string]int64)
	decoded := make(map[idcodec.Kind]int64)
	for business, namespace := range businessIDKinds {
		id, seen := decoded[namespace]
		if !seen {
			codec, err := idcodec.New(secret, namespace)
			if err != nil {
				return f, err
			}
			id, err = codec.Decode(idx)
			if err != nil && !errors.Is(err, idcodec.ErrInvalid) {
				return f, err
			}
			decoded[namespace] = id
		}
		if id > 0 {
			f.BusinessIDs[string(business)] = id
		}
	}
	return f, nil
}

func (s *Service) FilteredEntries(ctx context.Context, userID int64, filter model.StatementFilter, before int64, limit int) (EntryPage, error) {
	kind := filter.Kind
	_, known := model.Lookup(kind)
	if userID <= 0 || (kind != "" && !known) || before < 0 || limit < 1 || limit > MaxEntryPageSize {
		return EntryPage{}, apperror.New(apperror.InvalidArgument, fmt.Errorf("invalid statement owner, filter or page"))
	}
	rows, err := s.accounts.ListEntries(ctx, userID, filter, before, limit+1)
	if err != nil {
		return EntryPage{}, fmt.Errorf("list entries for user %d: %w", userID, err)
	}
	page := EntryPage{Entries: rows}
	if len(rows) > limit {
		page.Entries = rows[:limit]
		page.NextID = page.Entries[limit-1].ID
	}
	for _, row := range page.Entries {
		definition, ok := model.Lookup(row.Kind)
		_, sourceKnown := BusinessType(row.BusinessType).IDKind()
		if !ok || !sourceKnown || definition.Unit != row.Unit || (Side(row.Side) != SideCredit && Side(row.Side) != SideDebit) || !row.Amount.IsPositive() || (row.BalancePart != model.BalanceAvailable && row.BalancePart != model.BalanceHeld) || (row.BalancePart == model.BalanceHeld && !definition.AllowHeld) {
			return EntryPage{}, fmt.Errorf("stored ledger entry %d has invalid kind, source, unit, side or amount", row.ID)
		}
		for _, value := range []decimal.Decimal{row.Amount, row.BalanceAfter} {
			if err := definition.ValidateBalances(value, decimal.Zero); err != nil {
				return EntryPage{}, fmt.Errorf("stored ledger entry %d: %w", row.ID, err)
			}
		}
	}
	return page, nil
}
