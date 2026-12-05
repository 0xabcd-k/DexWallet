package backoffice

import (
	"context"
	"slices"
	"strings"

	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func (s *Service) CanPreviewNileTRX(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.chainOrderOpen(row) && chain.SupportsMerchantNileTRXPreview()
}

func (s *Service) chainOrderOpen(row model.MerchantOrder) bool {
	return s.localPaymentsEnabled && row.State == OrderOpen && slices.Contains(strings.Split(row.Methods, ","), OrderChain)
}

func (s *Service) CanPreviewNileUSDT(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.chainOrderOpen(row) && chain.SupportsMerchantNileUSDTPreview()
}

func (s *Service) chainOrderForPreview(ctx context.Context, actor user.Actor, token string, enabled bool) (model.MerchantOrder, error) {
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return row, err
	}
	if !enabled || !s.chainOrderOpen(row) {
		return row, apperror.New(apperror.Unprocessable, nil)
	}
	return row, s.checkMerchantQuotePayer(ctx, row, actor)
}

func (s *Service) PreviewMerchantNileTRX(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string) (model.MerchantOrder, chainassets.MerchantNileTRXPreview, error) {
	var empty chainassets.MerchantNileTRXPreview
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantNileTRXPreview())
	if err != nil {
		return row, empty, err
	}
	q, err := chain.PreviewMerchantNileTRX(ctx, actor.UserID, wallet, row.AmountUsd, row.ExpiresAt)
	return row, q, err
}

func (s *Service) PreviewMerchantNileUSDT(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string) (model.MerchantOrder, chainassets.MerchantNileUSDTPreview, error) {
	var empty chainassets.MerchantNileUSDTPreview
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantNileUSDTPreview())
	if err != nil {
		return row, empty, err
	}
	q, err := chain.PreviewMerchantNileUSDT(ctx, actor.UserID, wallet, row.AmountUsd, row.ExpiresAt)
	return row, q, err
}
