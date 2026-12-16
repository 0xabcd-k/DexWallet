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

type GetMerchantWebhookLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetMerchantWebhookLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetMerchantWebhookLogic {
	return &GetMerchantWebhookLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetMerchantWebhookLogic) GetMerchantWebhook(req *types.MerchantWebhookQuery) (resp *types.MerchantWebhookResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	return webhookReply(l.ctx, l.svcCtx.Backoffice, a.Actor, req.Page, req.OrderNo)
}

func webhookReply(ctx context.Context, s *domain.Service, a domain.Actor, page int64, orderNo string) (*types.MerchantWebhookResponse, error) {
	v, err := s.Webhook(ctx, a, page, orderNo)
	if err != nil {
		return nil, err
	}
	idx, err := s.Idx(domain.MerchantProfile, v.Settings.MerchantId)
	if err != nil {
		return nil, err
	}
	data := types.MerchantWebhookData{MerchantIdx: idx, Endpoint: v.Settings.Endpoint, Version: v.Settings.Version, Available: s.WebhooksEnabled(), PublicKey: v.PublicKey, Audience: v.Audience, Items: make([]types.MerchantDeliveryData, 0, len(v.Items))}
	for _, r := range v.Items {
		id, err := s.Idx(domain.DeliveryRealm, r.Id)
		if err != nil {
			return nil, err
		}
		item := types.MerchantDeliveryData{EventType: domain.WebhookType(r.OrderNo, r.IsRefund), EventIdx: id, OrderNo: r.OrderNo, State: r.State, Attempts: r.Attempts, EndpointVersion: r.EndpointVersion, CreatedAt: r.CreatedAt.UnixMilli(), LastOutcome: r.LastOutcome, HttpStatus: r.HTTPStatus}
		if r.DueAt.Valid {
			item.DueAt = r.DueAt.Time.UnixMilli()
		}
		data.Items = append(data.Items, item)
	}
	return &types.MerchantWebhookResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(ctx), Data: data}, nil
}
