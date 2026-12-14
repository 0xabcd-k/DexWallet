// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeCombinedSolReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeCombinedSolReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeCombinedSolReturnLogic {
	return &AuthorizeCombinedSolReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeCombinedSolReturnLogic) AuthorizeCombinedSolReturn(req *types.CombinedSolReturnRequest) (resp *types.CombinedSolReturnResponse, err error) {
	svc, actor, e := combinedReturnService(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	r, e := svc.Authorize(l.ctx, l.svcCtx.Users, actor, req.ShareToken, solreturn.Key{Signature: req.Signature, Instruction: req.Instruction}, req.FeeQuoteIdx, req.FeeCapUsd, req.FundingCapUsd, req.FeeRule)
	if e != nil {
		return nil, e
	}
	return &types.CombinedSolReturnResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: combinedReturnView(r)}, nil
}
