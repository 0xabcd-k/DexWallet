package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
	"github.com/shopspring/decimal"
)

func (s *Service) CanPreviewCombinedTON(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.canSplitOrder(row) && chain.SupportsMerchantTONPreview()
}

type CombinedTONPreview struct {
	combinedSplit
	Estimate        chainassets.MerchantTONPreview
	RequiredUSD     decimal.Decimal
	InsufficientUSD bool
}

func (s *Service) PreviewCombinedTON(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, balance, wallet string) (CombinedTONPreview, error) {
	var out CombinedTONPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return out, err
	}
	if !s.CanPreviewCombinedTON(row, chain) {
		return out, apperror.New(apperror.Unprocessable, nil)
	}
	out.combinedSplit, err = s.splitOrder(ctx, row, actor, balance)
	if err != nil {
		return out, err
	}
	// Estimate change on the TON shortfall without issuing a single-asset fee offer.
	q, err := chain.PreviewMerchantTON(ctx, actor.UserID, out.OrderIdx, out.ChainUSD, wallet, row.ExpiresAt, true)
	if err != nil {
		return out, err
	}
	q.Execution = nil
	out.Estimate = q
	// Both caps were independently rounded down to cents at the order rate.
	out.RequiredUSD = out.BalanceUSD.Add(decimal.RequireFromString(q.FailureBudgetUSD)).Add(decimal.RequireFromString(q.ChangeBudgetUSD))
	out.InsufficientUSD, err = s.checkSplitFunding(ctx, actor.UserID, out.RequiredUSD, q.ExpiresAt)
	return out, err
}
