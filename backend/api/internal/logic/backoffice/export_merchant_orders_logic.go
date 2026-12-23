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

type ExportMerchantOrdersLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewExportMerchantOrdersLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExportMerchantOrdersLogic {
	return &ExportMerchantOrdersLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ExportMerchantOrdersLogic) ExportMerchantOrders(req *types.MerchantOrderListRequest) (resp *types.MerchantOrderExportResponse, err error) {
	s := l.svcCtx.Backoffice
	rows, state, err := s.OrderExport(l.ctx, orderFilter(req))
	if err != nil {
		return nil, err
	}
	items, err := orderSummaries(s, rows)
	if err != nil {
		return nil, err
	}
	data := types.MerchantOrderExportData{State: state, Limit: domain.OrderExportLimit, Items: items}
	return &types.MerchantOrderExportResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}

func orderSummaries(s *domain.Service, rows []domain.OrderListItem) ([]types.MerchantOrderExportRow, error) {
	items := make([]types.MerchantOrderExportRow, 0, len(rows))
	for _, row := range rows {
		order, err := httpapi.OrderData(s, row.MerchantOrder)
		if err != nil {
			return nil, err
		}
		item := types.MerchantOrderExportRow{
			Idx: order.Idx, OrderNo: order.OrderNo, Title: order.Title, CreatedAt: order.CreatedAt, ExpiresAt: order.ExpiresAt,
			AmountUsd: order.AmountUsd, FeeUsd: order.FeeUsd, State: order.State, PaidMethod: order.PaidMethod,
			RefundState: row.RefundState, DeliveryState: row.DeliveryState,
		}
		if row.PostedAt.Valid {
			item.PostedAt = row.PostedAt.Time.UnixMilli()
		}
		items = append(items, item)
	}
	return items, nil
}
