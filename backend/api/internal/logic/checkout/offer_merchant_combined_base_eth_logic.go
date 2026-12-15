// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OfferMerchantCombinedBaseEthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfferMerchantCombinedBaseEthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfferMerchantCombinedBaseEthLogic {
	return &OfferMerchantCombinedBaseEthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OfferMerchantCombinedBaseEthLogic) OfferMerchantCombinedBaseEth(req *types.MerchantCombinedBaseEthPreviewRequest) (resp *types.MerchantCombinedBaseEthPreviewResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.OfferCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, chainassets.BaseSepoliaETH, req.ShareToken, req.BalanceUsd, req.WalletAddress)
	if err != nil {
		return nil, err
	}
	return combinedBasePreviewReply(l.ctx, q), nil
}
