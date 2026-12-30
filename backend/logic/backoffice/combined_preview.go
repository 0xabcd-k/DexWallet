package backoffice

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	am "github.com/0xabcd-k/DexWallet/backend/model/account"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

// Keep past releases visible when the order closes or new payments are disabled.
func (s *Service) CombinedReturnProgress(ctx context.Context, row model.MerchantOrder, payer int64) ([]am.ReturnProgress, error) {
	if !slices.Contains(strings.Split(row.Methods, ","), OrderCombined) {
		return nil, nil
	}
	return am.CombinedReturnProgress(ctx, s.store.conn, payer, row.Id)
}

func (s *Service) canSplitOrder(row model.MerchantOrder) bool {
	return s.localPaymentsEnabled && row.State == OrderOpen && row.AmountUsd.GreaterThan(decimal.New(1, -2)) &&
		slices.Contains(strings.Split(row.Methods, ","), OrderCombined)
}

type combinedSplit struct {
	OrderIdx                       string
	OrderUSD, BalanceUSD, ChainUSD decimal.Decimal
}

func (s *Service) splitOrder(ctx context.Context, row model.MerchantOrder, actor user.Actor, balance string) (combinedSplit, error) {
	principal, err := transfer.ParseAmount(balance)
	if err != nil || principal.GreaterThanOrEqual(row.AmountUsd) {
		return combinedSplit{}, apperror.New(apperror.InvalidArgument, errors.New("balance share must be positive and below the order total"))
	}
	if err = s.checkMerchantQuotePayer(ctx, row, actor); err != nil {
		return combinedSplit{}, err
	}
	idx, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return combinedSplit{}, err
	}
	return combinedSplit{OrderIdx: idx, OrderUSD: row.AmountUsd, BalanceUSD: principal, ChainUSD: row.AmountUsd.Sub(principal)}, nil
}

func (s *Service) checkSplitFunding(ctx context.Context, payer int64, required decimal.Decimal, expiresAt int64) (insufficient bool, err error) {
	err = s.accounts.CheckAvailableUSD(ctx, payer, required)
	var app *apperror.Error
	if err != nil && (!errors.As(err, &app) || app.Code != apperror.InsufficientBalance) {
		return false, err
	}
	if time.Now().UnixMilli() >= expiresAt {
		return false, apperror.New(apperror.Conflict, errors.New("combined quote expired"))
	}
	return err != nil, nil
}

func (s *Service) CanPreviewCombinedBase(row model.MerchantOrder, chain *chainassets.Service, asset string) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantBase(asset)
}

type CombinedBasePreview struct {
	combinedSplit
	Estimate        chainassets.CombinedBaseEstimate
	RequiredUSD     decimal.Decimal
	InsufficientUSD bool
	ExpiresAt       int64
}

func (s *Service) PreviewCombinedBase(ctx context.Context, chain *chainassets.Service, actor user.Actor, asset, token, balance, wallet string) (CombinedBasePreview, error) {
	var empty CombinedBasePreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return empty, err
	}
	if !s.CanPreviewCombinedBase(row, chain, asset) {
		return empty, apperror.New(apperror.Unprocessable, nil)
	}
	split, err := s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return empty, err
	}
	q, err := chain.EstimateCombinedBase(ctx, actor.UserID, asset, split.OrderIdx, split.ChainUSD.StringFixed(2), wallet)
	if err != nil {
		return empty, err
	}
	// A failed payment and a change transfer have independent USD ceilings.
	required := split.BalanceUSD.Add(q.Budgets.PaymentUSD).Add(q.Budgets.ChangeUSD)
	expires := min(q.Snapshot.ExpiresAt, row.ExpiresAt.UnixMilli())
	insufficient, err := s.checkSplitFunding(ctx, actor.UserID, required, expires)
	if err != nil {
		return empty, err
	}
	return CombinedBasePreview{combinedSplit: split, Estimate: q, RequiredUSD: required, InsufficientUSD: insufficient, ExpiresAt: expires}, nil
}
