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

type AuthorizeMerchantCombinedSolLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeMerchantCombinedSolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeMerchantCombinedSolLogic {
	return &AuthorizeMerchantCombinedSolLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeMerchantCombinedSolLogic) AuthorizeMerchantCombinedSol(req *types.AuthorizeMerchantSolRequest) (resp *types.MerchantCheckoutResponse, err error) {
	return authorizeCombined(l.ctx, l.svcCtx, req, chainassets.SolanaDevnetSOL)
}

func authorizeCombined(ctx context.Context, services *svc.ServiceContext, req *types.AuthorizeMerchantSolRequest, asset string) (*types.MerchantCheckoutResponse, error) {
	a, err := httpapi.Authorized(ctx)
	if err != nil {
		return nil, err
	}
	s := services.Backoffice
	if s == nil || services.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, err := s.AuthorizeCombinedSolana(ctx, services.ChainAssets, a.Actor, req.ShareToken, req.QuoteIdx, req.UserSignature, req.SolFailureFeeCapUsd, asset)
	return httpapi.CheckoutReply(ctx, s, services.ChainAssets, a, row, err)
}
