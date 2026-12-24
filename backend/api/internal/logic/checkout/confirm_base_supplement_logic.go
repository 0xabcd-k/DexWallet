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

type ConfirmBaseSupplementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewConfirmBaseSupplementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ConfirmBaseSupplementLogic {
	return &ConfirmBaseSupplementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ConfirmBaseSupplementLogic) ConfirmBaseSupplement(req *types.BaseSupplementConfirmRequest) (resp *types.BaseSupplementResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.ConfirmBaseSupplement(l.ctx, actor, req.RequestIdx, req.ProposalIdx, req.WalletSignature, req.SignedUntil)
	if e != nil {
		return nil, e
	}
	return &types.BaseSupplementResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: baseSupplementItem(v)}, nil
}
