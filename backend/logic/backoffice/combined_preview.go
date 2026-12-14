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
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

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

func (s *Service) CanPreviewCombinedBaseETH(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantBase(chainassets.BaseSepoliaETH)
}

type CombinedBaseETHPreview struct {
	combinedSplit
	Estimate        chainassets.CombinedBaseETHEstimate
	RequiredUSD     decimal.Decimal
	InsufficientUSD bool
	ExpiresAt       int64
}

func (s *Service) PreviewCombinedBaseETH(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, balance, wallet string) (CombinedBaseETHPreview, error) {
	var empty CombinedBaseETHPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return empty, err
	}
	if !s.CanPreviewCombinedBaseETH(row, chain) {
		return empty, apperror.New(apperror.Unprocessable, nil)
	}
	split, err := s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return empty, err
	}
	q, err := chain.EstimateCombinedBaseETH(ctx, actor.UserID, split.OrderIdx, split.ChainUSD.StringFixed(2), wallet)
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
	return CombinedBaseETHPreview{combinedSplit: split, Estimate: q, RequiredUSD: required, InsufficientUSD: insufficient, ExpiresAt: expires}, nil
}
