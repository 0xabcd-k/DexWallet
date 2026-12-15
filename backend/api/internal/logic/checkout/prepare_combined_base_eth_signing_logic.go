// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type PrepareCombinedBaseEthSigningLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareCombinedBaseEthSigningLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareCombinedBaseEthSigningLogic {
	return &PrepareCombinedBaseEthSigningLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareCombinedBaseEthSigningLogic) PrepareCombinedBaseEthSigning(req *types.MerchantCombinedBaseEthAttemptRequest) (resp *types.MerchantBaseEthQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	q, err := s.PrepareCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, chainassets.BaseSepoliaETH, req.ShareToken, req.QuoteIdx)
	if err != nil {
		return nil, err
	}
	return merchantBaseETHSigningReply(l.ctx, q)
}
