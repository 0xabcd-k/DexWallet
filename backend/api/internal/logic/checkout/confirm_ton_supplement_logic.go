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

type ConfirmTonSupplementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewConfirmTonSupplementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ConfirmTonSupplementLogic {
	return &ConfirmTonSupplementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ConfirmTonSupplementLogic) ConfirmTonSupplement(req *types.TonSupplementConfirmRequest) (resp *types.TonSupplementResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.ConfirmTONSupplement(l.ctx, actor, req.RequestIdx, req.ProposalIdx, req.PublicKey, req.WalletSignature, req.SignedUntil)
	if e != nil {
		return nil, e
	}
	return &types.TonSupplementResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: tonSupplementItem(v)}, nil
}
