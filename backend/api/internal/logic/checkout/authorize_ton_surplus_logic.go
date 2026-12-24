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

type AuthorizeTonSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeTonSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeTonSurplusLogic {
	return &AuthorizeTonSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeTonSurplusLogic) AuthorizeTonSurplus(req *types.TonSurplusAuthorizeRequest) (resp *types.TonSurplusResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.AuthorizeTONSurplus(l.ctx, actor, req.EventIdx, req.QuoteIdx, req.WalletSignature, req.AcceptFunding)
	if e != nil {
		return nil, e
	}
	d := tonSurplusItem(v)
	return &types.TonSurplusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
