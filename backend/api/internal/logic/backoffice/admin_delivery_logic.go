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

type AdminDeliveryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminDeliveryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminDeliveryLogic {
	return &AdminDeliveryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminDeliveryLogic) AdminDelivery(req *types.AdminDeliveryRequest) (resp *types.AdminDeliveryResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	v, err := l.svcCtx.Backoffice.AdminDelivery(l.ctx, a.Actor, req.EventIdx, req.Page)
	if err != nil {
		return nil, err
	}
	event := v.Event
	data := types.AdminDeliveryData{
		EventIdx: event.EventIdx, EventType: event.Type, EventVersion: event.Version, MerchantIdx: event.MerchantIdx, MerchantName: v.MerchantName,
		OrderIdx: event.OrderIdx, OrderNo: event.OrderNo, PaymentIdx: event.PaymentIdx, RefundIdx: event.RefundIdx, AmountUsd: event.Amount,
		State: v.State, CreatedAt: event.CreatedAt, Attempts: v.Attempts, EndpointVersion: v.EndpointVersion, CurrentVersion: v.CurrentVersion,
		RetryStatus: v.RetryStatus, History: deliveryHistory(v.History),
	}
	if v.DueAt.Valid {
		data.DueAt = v.DueAt.Time.UnixMilli()
	}
	return &types.AdminDeliveryResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
