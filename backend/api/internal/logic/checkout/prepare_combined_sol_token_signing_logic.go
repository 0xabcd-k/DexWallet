// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PrepareCombinedSolTokenSigningLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareCombinedSolTokenSigningLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareCombinedSolTokenSigningLogic {
	return &PrepareCombinedSolTokenSigningLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareCombinedSolTokenSigningLogic) PrepareCombinedSolTokenSigning(req *types.MerchantCombinedSolSigningRequest) (resp *types.MerchantSolTokenQuoteResponse, err error) {
	q, err := prepareCombinedSigning(l.ctx, l.svcCtx, req, l.svcCtx.ChainAssets.MerchantTestUSDTAssetID())
	if err != nil {
		return nil, err
	}
	return merchantSolTokenQuoteReply(l.ctx, q)
}
