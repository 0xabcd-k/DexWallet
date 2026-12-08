// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeMerchantTonLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeMerchantTonLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeMerchantTonLogic {
	return &AuthorizeMerchantTonLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeMerchantTonLogic) AuthorizeMerchantTon(req *types.MerchantTonAuthorizeRequest) (resp *types.MerchantTonFeeStateResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.Backoffice == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	state, err := l.svcCtx.Backoffice.AuthorizeMerchantTON(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.QuoteIdx, req.UserSignature, req.OrderSignature, req.AssetId)
	if err != nil {
		return nil, err
	}
	return &types.MerchantTonFeeStateResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MerchantTonFeeStateData{QuoteIdx: req.QuoteIdx, State: state.State, ExpiresAt: state.ExpiresAt}}, nil
}
