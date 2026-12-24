// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PrepareBaseSupplementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPrepareBaseSupplementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PrepareBaseSupplementLogic {
	return &PrepareBaseSupplementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PrepareBaseSupplementLogic) PrepareBaseSupplement(req *types.PrepareBaseSupplementRequest) (resp *types.MatchReceiptResponse, err error) {
	auth, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	err = l.svcCtx.Backoffice.PrepareBaseSupplement(l.ctx, auth.Actor, domain.ReceiptMatch{
		EventIdx: req.Idx, RequestIdx: req.RequestIdx, Signature: req.Signature, Revision: req.Revision, Reason: req.Reason,
	}, req.SecondEventIdx)
	if err != nil {
		return nil, err
	}
	return &types.MatchReceiptResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.MatchReceiptData{EventIdx: req.Idx, RequestIdx: req.RequestIdx}}, nil
}
