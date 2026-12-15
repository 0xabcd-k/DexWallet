// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/internal/baseusdc"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type PrepareCombinedBaseUsdcSigningLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareCombinedBaseUsdcSigningLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareCombinedBaseUsdcSigningLogic {
	return &PrepareCombinedBaseUsdcSigningLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareCombinedBaseUsdcSigningLogic) PrepareCombinedBaseUsdcSigning(req *types.MerchantCombinedBaseUsdcAttemptRequest) (resp *types.MerchantBaseUsdcQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PrepareCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, baseusdc.AssetID, req.ShareToken, req.QuoteIdx)
	if err != nil {
		return nil, err
	}
	return merchantBaseUSDCSigningReply(l.ctx, q)
}
