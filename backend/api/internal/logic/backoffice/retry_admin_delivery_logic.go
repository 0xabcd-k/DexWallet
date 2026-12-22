// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type RetryAdminDeliveryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRetryAdminDeliveryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RetryAdminDeliveryLogic {
	return &RetryAdminDeliveryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RetryAdminDeliveryLogic) RetryAdminDelivery(req *types.RetryAdminDeliveryRequest) (resp *types.RetryAdminDeliveryResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	err = l.svcCtx.Backoffice.RetryAdminDelivery(l.ctx, a.Actor, req.EventIdx, req.ExpectedVersion, req.ExpectedAttempts, req.Reason)
	if err != nil {
		return nil, err
	}
	return &types.RetryAdminDeliveryResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.RetryAdminDeliveryData{EventIdx: req.EventIdx}}, nil
}
