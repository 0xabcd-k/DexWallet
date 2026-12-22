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

type ListMerchantOrdersLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListMerchantOrdersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMerchantOrdersLogic {
	return &ListMerchantOrdersLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListMerchantOrdersLogic) ListMerchantOrders(req *types.MerchantOrderListRequest) (resp *types.MerchantOrderListResponse, err error) {
	s := l.svcCtx.Backoffice
	rows, err := s.OrderList(l.ctx, req.Page, orderFilter(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.MerchantOrderData, 0, len(rows))
	for _, row := range rows {
		v, err := httpapi.OrderData(s, row.MerchantOrder)
		if err != nil {
			return nil, err
		}
		v.RefundState, v.DeliveryState = row.RefundState, row.DeliveryState
		v.WebhookAttention = row.DeliveryState == domain.DeliveryAttention
		if row.PostedAt.Valid {
			v.PostedAt = row.PostedAt.Time.UnixMilli()
		}
		items = append(items, v)
	}
	return &types.MerchantOrderListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MerchantOrderListData{Items: items}}, nil
}

func orderFilter(req *types.MerchantOrderListRequest) domain.OrderFilter {
	return domain.OrderFilter{View: req.View, OrderNo: req.OrderNo, OrderIdx: req.OrderIdx, CreatedFrom: req.CreatedFrom, CreatedTo: req.CreatedTo,
		MinUSD: req.MinUsd, MaxUSD: req.MaxUsd, PaymentState: req.PaymentState, RefundState: req.RefundState, DeliveryState: req.DeliveryState}
}
