// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OfferMerchantCombinedTonUsdtLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfferMerchantCombinedTonUsdtLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfferMerchantCombinedTonUsdtLogic {
	return &OfferMerchantCombinedTonUsdtLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OfferMerchantCombinedTonUsdtLogic) OfferMerchantCombinedTonUsdt(req *types.MerchantCombinedTonPreviewRequest) (resp *types.MerchantCombinedTonUsdtPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PreviewCombinedTONUSDT(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.BalanceUsd, req.WalletAddress, true)
	if err != nil {
		return nil, err
	}
	return combinedTONUSDTResponse(l.ctx, q)
}
