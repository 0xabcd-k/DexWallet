// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type OfferMerchantCombinedUsdcLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOfferMerchantCombinedUsdcLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OfferMerchantCombinedUsdcLogic {
	return &OfferMerchantCombinedUsdcLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OfferMerchantCombinedUsdcLogic) OfferMerchantCombinedUsdc(req *types.MerchantCombinedUsdcPreviewRequest) (resp *types.MerchantCombinedUsdcPreviewResponse, err error) {
	return combinedUsdcQuote(l.ctx, l.svcCtx, req, true)
}
