// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OfferMerchantCombinedBaseUsdcLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfferMerchantCombinedBaseUsdcLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfferMerchantCombinedBaseUsdcLogic {
	return &OfferMerchantCombinedBaseUsdcLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OfferMerchantCombinedBaseUsdcLogic) OfferMerchantCombinedBaseUsdc(req *types.MerchantCombinedBaseUsdcPreviewRequest) (resp *types.MerchantCombinedBaseUsdcPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.OfferCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, baseusdc.AssetID, req.ShareToken, req.BalanceUsd, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	return combinedBaseUsdcPreviewReply(l.ctx, q), nil
}
