// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OfferMerchantCombinedSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfferMerchantCombinedSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfferMerchantCombinedSolTokenLogic {
	return &OfferMerchantCombinedSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OfferMerchantCombinedSolTokenLogic) OfferMerchantCombinedSolToken(req *types.MerchantCombinedSolTokenPreviewRequest) (resp *types.MerchantCombinedSolTokenPreviewResponse, err error) {
	return combinedSolTokenQuote(l.ctx, l.svcCtx, req, true)
}
