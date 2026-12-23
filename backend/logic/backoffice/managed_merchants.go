package backoffice

import (
	"context"
	"errors"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const (
	LookupMerchant   = "merchant"
	LookupEnterprise = "enterprise"
	LookupAccount    = "account"
)

// Match the application queue's visibility. A draft is private to its owner.
// Lookup never assumes the merchant's session or grants access to checkout links.
func (s *Service) managedMerchant(ctx context.Context, a Actor, by, value string) (Onboarding, error) {
	var p Onboarding
	if _, err := s.check(ctx, s.store, a, true, false); err != nil {
		return p, err
	}
	value = strings.TrimSpace(value)
	var predicate string
	var realm Realm
	var arg any
	switch by {
	case LookupMerchant:
		predicate, realm = "p.id=?", MerchantProfile
	case LookupEnterprise:
		predicate, realm = "e.id=?", Enterprise
	case LookupAccount:
		predicate, realm = "u.id=?", Merchant
	case LookupEmail:
		email, err := emailAddress(value)
		if err != nil {
			return p, err
		}
		predicate, arg = "u.email=?", email
	default:
		return p, apperror.New(apperror.InvalidArgument, nil)
	}
	if realm != "" {
		id, err := s.Decode(realm, value)
		if err != nil || id <= 0 {
			return p, apperror.New(apperror.InvalidArgument, err)
		}
		arg = id
	}
	err := s.store.conn.QueryRowCtx(ctx, &p, onboardingSelect+" WHERE p.state<>? AND "+predicate, Draft, arg)
	if errors.Is(err, sqlx.ErrNotFound) {
		return p, apperror.New(apperror.NotFound, err)
	}
	return p, err
}

func (s *Service) LookupManagedMerchant(ctx context.Context, a Actor, by, value string) (Onboarding, PayableTotals, error) {
	p, err := s.managedMerchant(ctx, a, by, value)
	if err != nil {
		return p, PayableTotals{}, err
	}
	totals, err := s.store.payableTotals(ctx, p.MerchantID)
	return p, totals, err
}

func (s *Service) ManagedMerchantOrders(ctx context.Context, a Actor, idx string, page int64, orderNo, orderIdx string) ([]OrderListItem, error) {
	p, err := s.managedMerchant(ctx, a, LookupMerchant, idx)
	if err != nil {
		return nil, err
	}
	if page < 1 || page > 1000000 {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	f := OrderFilter{View: OrderViewAll, OrderNo: orderNo, OrderIdx: orderIdx}
	return s.merchantOrders(ctx, p.MerchantID, f, PageSize, (page-1)*PageSize)
}

func (s *Service) ManagedMerchantSettlements(ctx context.Context, a Actor, idx string, page int64, settlementIdx string) ([]SolSettlement, error) {
	p, err := s.managedMerchant(ctx, a, LookupMerchant, idx)
	if err != nil {
		return nil, err
	}
	return s.merchantSettlements(ctx, p.MerchantID, page, settlementIdx)
}
