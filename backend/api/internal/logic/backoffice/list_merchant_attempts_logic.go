// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	model "github.com/0xabcd-k/DexWallet/backend/model/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListMerchantAttemptsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListMerchantAttemptsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListMerchantAttemptsLogic {
	return &ListMerchantAttemptsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListMerchantAttemptsLogic) ListMerchantAttempts(req *types.MerchantAttemptQuery) (resp *types.MerchantAttemptResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.Backoffice.WebhookAttempts(l.ctx, a.Actor, req.EventIdx, req.Page)
	if err != nil {
		return nil, err
	}
	return &types.MerchantAttemptResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MerchantAttemptsData{Items: deliveryHistory(rows)}}, nil
}

func deliveryHistory(rows []model.MerchantDeliveryAttempt) []types.MerchantAttemptData {
	items := make([]types.MerchantAttemptData, 0, len(rows))
	for _, r := range rows {
		item := types.MerchantAttemptData{Attempt: r.Attempt, EndpointVersion: r.EndpointVersion, Outcome: r.Outcome, HttpStatus: r.HttpStatus, StartedAt: r.StartedAt.UnixMilli()}
		if r.FinishedAt.Valid {
			item.FinishedAt = r.FinishedAt.Time.UnixMilli()
		}
		items = append(items, item)
	}
	return items
}
