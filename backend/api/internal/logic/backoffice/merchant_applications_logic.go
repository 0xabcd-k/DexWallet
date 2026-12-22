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

type MerchantApplicationsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMerchantApplicationsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MerchantApplicationsLogic {
	return &MerchantApplicationsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MerchantApplicationsLogic) MerchantApplications(req *types.MerchantApplicationListRequest) (resp *types.MerchantApplicationsResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	rows, err := l.svcCtx.Backoffice.Applications(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.MerchantOnboardingData, 0, len(rows))
	for _, row := range rows {
		item, err := onboardingData(l.svcCtx.Backoffice, row)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return &types.MerchantApplicationsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MerchantApplicationsData{Items: items}}, nil
}

func queuePage(req *types.MerchantApplicationListRequest) domain.QueuePage {
	return domain.QueuePage{Page: req.Page, FocusIdx: req.FocusIdx, Version: req.Version}
}
