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

type AuthorizeSolShortfallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeSolShortfallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeSolShortfallLogic {
	return &AuthorizeSolShortfallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeSolShortfallLogic) AuthorizeSolShortfall(req *types.SolShortfallAuthorizeRequest) (resp *types.SolShortfallResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.AuthorizeSolShortfall(l.ctx, actor, req.AttemptIdx, req.WalletSignature)
	if e != nil {
		return nil, e
	}
	return &types.SolShortfallResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: shortfallItem(v)}, nil
}
