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
	return s.localPaymentsEnabled && chain.SupportsMerchantNileTRXPreview() && row.State == OrderOpen && slices.Contains(strings.Split(row.Methods, ","), OrderChain)
}

func (s *Service) PreviewMerchantNileTRX(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string) (model.MerchantOrder, chainassets.MerchantNileTRXPreview, error) {
	var empty chainassets.MerchantNileTRXPreview
	row, err := s.Checkout(ctx, token)
	if err != nil {
		return row, empty, err
	}
	if !s.CanPreviewNileTRX(row, chain) {
		return row, empty, apperror.New(apperror.Unprocessable, nil)
	}
	if err := s.checkMerchantQuotePayer(ctx, row, actor); err != nil {
		return row, empty, err
	}
	q, err := chain.PreviewMerchantNileTRX(ctx, actor.UserID, wallet, row.AmountUsd, row.ExpiresAt)
	return row, q, err
}
