// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeCombinedBaseReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeCombinedBaseReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeCombinedBaseReturnLogic {
	return &AuthorizeCombinedBaseReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeCombinedBaseReturnLogic) AuthorizeCombinedBaseReturn(req *types.CombinedBaseReturnRequest) (resp *types.CombinedBaseReturnsResponse, err error) {
	s, actor, err := baseReturnService(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if err = s.Authorize(l.ctx, l.svcCtx.Users, actor, req.ShareToken, req.IncomingHash, req.FeeQuoteIdx, req.FeeCapUsd, req.FeeRule); err != nil {
		return nil, err
	}
	return baseReturnList(l.ctx, s, actor.UserID, req.ShareToken)
}
