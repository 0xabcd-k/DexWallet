package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/0xabcd-k/DexWallet/backend/logic/user"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"
)

func (s *Service) CanPreviewTON(row model.MerchantOrder, chain *chainassets.Service) bool {
	return s.chainOrderOpen(row) && chain.SupportsMerchantTONPreview()
}

func (s *Service) PreviewMerchantTON(ctx context.Context, chain *chainassets.Service, actor user.Actor, token, wallet string) (chainassets.MerchantTONPreview, error) {
	row, err := s.chainOrderForPreview(ctx, actor, token, chain.SupportsMerchantTONPreview())
	if err != nil {
		return chainassets.MerchantTONPreview{}, err
	}
	order, err := s.Idx(OrderRealm, row.Id)
	if err != nil {
		return chainassets.MerchantTONPreview{}, err
	}
	return chain.PreviewMerchantTON(ctx, actor.UserID, order, row.AmountUsd, wallet, row.ExpiresAt)
}
