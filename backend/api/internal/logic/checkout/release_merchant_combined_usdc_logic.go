// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReleaseMerchantCombinedUsdcLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReleaseMerchantCombinedUsdcLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReleaseMerchantCombinedUsdcLogic {
	return &ReleaseMerchantCombinedUsdcLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReleaseMerchantCombinedUsdcLogic) ReleaseMerchantCombinedUsdc(req *types.MerchantCombinedSolReleaseRequest) (resp *types.MerchantCombinedUsdcReservationResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.Backoffice == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	state, err := l.svcCtx.Backoffice.ReleaseCombinedSolana(l.ctx, a.Actor, req.ShareToken, req.QuoteIdx, chainassets.SolanaDevnetUSDC)
	return httpapi.CombinedUsdcReservationReply(l.ctx, state, err)
}
