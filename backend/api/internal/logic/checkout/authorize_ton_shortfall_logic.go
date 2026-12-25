// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeTonShortfallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeTonShortfallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeTonShortfallLogic {
	return &AuthorizeTonShortfallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeTonShortfallLogic) AuthorizeTonShortfall(req *types.TonShortfallAuthorizeRequest) (resp *types.TonShortfallResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.AuthorizeTONShortfall(l.ctx, l.svcCtx.ChainAssets, actor, req.AttemptIdx, req.WalletSignature, req.OrderSignature)
	if e != nil {
		return nil, e
	}
	return &types.TonShortfallResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: tonShortfallItem(v)}, nil
}
