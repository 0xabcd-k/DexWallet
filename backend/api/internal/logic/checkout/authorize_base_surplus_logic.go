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

type AuthorizeBaseSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeBaseSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeBaseSurplusLogic {
	return &AuthorizeBaseSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeBaseSurplusLogic) AuthorizeBaseSurplus(req *types.BaseSurplusAuthorizeRequest) (resp *types.BaseSurplusResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.AuthorizeBaseSurplus(l.ctx, actor, req.EventIdx, req.QuoteIdx, req.WalletSignature)
	if e != nil {
		return nil, e
	}
	d := baseSurplusItem(v)
	return &types.BaseSurplusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
