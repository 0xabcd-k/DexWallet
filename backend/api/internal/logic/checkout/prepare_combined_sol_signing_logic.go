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

type PrepareCombinedSolSigningLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareCombinedSolSigningLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareCombinedSolSigningLogic {
	return &PrepareCombinedSolSigningLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareCombinedSolSigningLogic) PrepareCombinedSolSigning(req *types.MerchantCombinedSolSigningRequest) (resp *types.MerchantSolQuoteResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if !l.svcCtx.ChainAssets.SupportsMerchantSol(chainassets.SolanaDevnetSOL) {
		return nil, apperror.New(apperror.Unprocessable, nil)
	}
	q, err := s.PrepareCombinedSolSigning(l.ctx, a.Actor, req.ShareToken, req.QuoteIdx)
	if err != nil {
		return nil, err
	}
	return merchantSOLQuoteReply(l.ctx, q)
}
