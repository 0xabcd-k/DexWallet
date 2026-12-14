// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeMerchantCombinedSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeMerchantCombinedSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeMerchantCombinedSolTokenLogic {
	return &AuthorizeMerchantCombinedSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeMerchantCombinedSolTokenLogic) AuthorizeMerchantCombinedSolToken(req *types.AuthorizeMerchantSolRequest) (resp *types.MerchantCheckoutResponse, err error) {
	return authorizeCombined(l.ctx, l.svcCtx, req, l.svcCtx.ChainAssets.MerchantTestUSDTAssetID())
}
