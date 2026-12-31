package account

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	model "github.com/0xabcd-k/DexWallet/backend/model/account"
)

const (
	AccountHistory = "account"
	ChainHistory   = "chain"
	PaymentHistory = "payments"
)

type RecordRequest struct {
	IncludeChainPayments               bool
	Scope, Status, BusinessIdx, Before string
	Limit                              int
}

type RecordPage struct {
	Items      []model.BusinessRecord
	NextCursor string
}

// An order may change status while paging. Carry its original position, not
// its mutable status. Only public identifiers leave this service.
func recordCursor(secret, before string) (model.RecordCursor, error) {
	var c model.RecordCursor
	if before == "" {
		return c, nil
	}
	invalid := apperror.New(apperror.InvalidArgument, fmt.Errorf("invalid business record cursor"))
	parts := strings.Split(before, ":")
	if len(parts) != 3 {
		return c, invalid
	}
	micros, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || micros <= 0 {
		return c, invalid
	}
	c.At = time.UnixMicro(micros).UTC()
	if c.At.Year() > 9999 {
		return c, invalid
	}
	c.Source = parts[1]
	switch b := BusinessType(model.RecordReference(c.Source)); b {
	case BusinessDeposit:
		if !depositOrderIdx.MatchString(parts[2]) {
			return c, invalid
		}
		c.OrderIdx = parts[2]
	case BusinessTransfer, BusinessRewardTransfer, BusinessReward, BusinessDraw, BusinessWithdrawal, BusinessPayment:
		kind, _ := b.IDKind()
		codec, err := idcodec.New(secret, kind)
		if err != nil {
			return c, err
		}
		c.ID, err = codec.Decode(parts[2])
		if err != nil {
			return c, invalid
		}
	default:
		return c, invalid
	}
	return c, nil
}

func (s *Service) BusinessRecords(ctx context.Context, owner int64, secret string, req RecordRequest) (RecordPage, error) {
	var page RecordPage
	if owner <= 0 || req.Scope != AccountHistory && req.Scope != ChainHistory && req.Scope != PaymentHistory || req.Limit < 1 || req.Limit > MaxEntryPageSize {
		return page, apperror.New(apperror.InvalidArgument, nil)
	}
	cursor, err := recordCursor(secret, req.Before)
	if err != nil {
		return page, err
	}
	filter, err := StatementFilter(secret, "", "", req.BusinessIdx)
	if err != nil {
		return page, err
	}
	rows, err := s.accounts.ListBusinessRecords(ctx, owner, model.RecordQuery{
		Payments: req.Scope == PaymentHistory, Chain: req.Scope == ChainHistory || req.Scope == PaymentHistory && req.IncludeChainPayments,
		Status: req.Status, Before: cursor, Filter: filter, Limit: req.Limit + 1,
	})
	if err != nil {
		return page, fmt.Errorf("business records for user %d: %w", owner, err)
	}
	more := len(rows) > req.Limit
	if more {
		rows = rows[:req.Limit]
	}
	for i := range rows {
		r := &rows[i]
		b := BusinessType(model.RecordReference(r.Source))
		if r.CreatedAt.IsZero() || r.Status == "" || r.AmountUSD.IsNegative() || !r.AmountUSD.Equal(r.AmountUSD.Truncate(2)) || r.Points.IsNegative() || !r.Points.IsInteger() {
			return page, fmt.Errorf("invalid %s business record for user %d", b, owner)
		}
		if b == BusinessDeposit {
			if !depositOrderIdx.MatchString(r.OrderIdx) || !depositOrderIdx.MatchString(r.QuoteIdx) || r.AssetID == "" {
				return page, fmt.Errorf("invalid deposit reference for user %d", owner)
			}
			continue
		}
		kind, _ := b.IDKind()
		codec, err := idcodec.New(secret, kind)
		if err != nil {
			return page, err
		}
		r.OrderIdx, err = codec.Encode(r.ID)
		if err != nil {
			return page, err
		}
	}
	if more {
		last := rows[len(rows)-1]
		page.NextCursor = fmt.Sprintf("%d:%s:%s", last.CreatedAt.UnixMicro(), last.Source, last.OrderIdx)
	}
	page.Items = rows
	return page, nil
}
