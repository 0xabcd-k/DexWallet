// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/solreturn"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteCombinedSolReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteCombinedSolReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteCombinedSolReturnLogic {
	return &QuoteCombinedSolReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteCombinedSolReturnLogic) QuoteCombinedSolReturn(req *types.CombinedSolReturnRequest) (resp *types.CombinedSolReturnResponse, err error) {
	svc, actor, e := combinedReturnService(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	if l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	r, e := svc.Quote(l.ctx, l.svcCtx.ChainAssets, actor, req.ShareToken, solreturn.Key{Signature: req.Signature, Instruction: req.Instruction})
	if e != nil {
		return nil, e
	}
	return &types.CombinedSolReturnResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: combinedReturnView(r)}, nil
}
