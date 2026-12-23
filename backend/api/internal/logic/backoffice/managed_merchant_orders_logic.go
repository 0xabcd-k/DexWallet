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

type ManagedMerchantOrdersLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewManagedMerchantOrdersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ManagedMerchantOrdersLogic {
	return &ManagedMerchantOrdersLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ManagedMerchantOrdersLogic) ManagedMerchantOrders(req *types.ManagedMerchantOrdersRequest) (resp *types.ManagedMerchantOrdersResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.ManagedMerchantOrders(l.ctx, a.Actor, req.MerchantIdx, req.Page, req.OrderNo, req.OrderIdx)
	if err != nil {
		return nil, err
	}
	items, err := orderSummaries(s, rows)
	if err != nil {
		return nil, err
	}
	return &types.ManagedMerchantOrdersResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.ManagedMerchantOrdersData{Items: items}}, nil
}
