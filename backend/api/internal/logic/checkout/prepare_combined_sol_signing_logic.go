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
	q, err := prepareCombinedSigning(l.ctx, l.svcCtx, req, chainassets.SolanaDevnetSOL)
	if err != nil {
		return nil, err
	}
	return merchantSOLQuoteReply(l.ctx, q)
}

func prepareCombinedSigning(ctx context.Context, services *svc.ServiceContext, req *types.MerchantCombinedSolSigningRequest, asset string) (chainassets.DepositPreview, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return chainassets.DepositPreview{}, err
	}
	s := services.Backoffice
	if s == nil || services.ChainAssets == nil {
		return chainassets.DepositPreview{}, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if !services.ChainAssets.SupportsMerchantSol(asset) {
		return chainassets.DepositPreview{}, apperror.New(apperror.Unprocessable, nil)
	}
	return s.PrepareCombinedSigning(ctx, a.Actor, req.ShareToken, req.QuoteIdx, asset)
}
