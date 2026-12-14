// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PrepareCombinedUsdcSigningLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareCombinedUsdcSigningLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareCombinedUsdcSigningLogic {
	return &PrepareCombinedUsdcSigningLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareCombinedUsdcSigningLogic) PrepareCombinedUsdcSigning(req *types.MerchantCombinedSolSigningRequest) (resp *types.MerchantUsdcQuoteResponse, err error) {
	q, err := prepareCombinedSigning(l.ctx, l.svcCtx, req, chainassets.SolanaDevnetUSDC)
	if err != nil {
		return nil, err
	}
	return merchantUSDCQuoteReply(l.ctx, q)
}
