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

type OwnMerchantDashboardLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnMerchantDashboardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnMerchantDashboardLogic {
	return &OwnMerchantDashboardLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnMerchantDashboardLogic) OwnMerchantDashboard() (resp *types.MerchantDashboardResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.OwnMerchantDashboard(l.ctx, a.Actor)
	if err != nil {
		return nil, err
	}
	profile, err := onboardingData(svc, v.Profile)
	if err != nil {
		return nil, err
	}
	data := types.MerchantDashboardData{
		MerchantIdx: profile.MerchantIdx, DisplayName: profile.Details.DisplayName, State: profile.State, Reason: profile.Reason,
		OrderCount: v.OrderCount, TodayPaidCount: v.TodayPaidCount, TodayPaidUsd: v.TodayPaid.StringFixed(2),
		OpenCount: v.OpenCount, ProcessingCount: v.ProcessingCount, RefundingCount: v.RefundingCount,
		RefundingUsd: v.Refunding.StringFixed(2), AttentionCount: v.AttentionCount,
		RefundHeldUsd: v.RefundHeld.StringFixed(2), SettlementHeldUsd: v.SettlementHeld.StringFixed(2), AvailableUsd: v.Available.StringFixed(2),
	}
	if !v.AsOf.IsZero() {
		data.AsOf = v.AsOf.UnixMilli()
	}
	return &types.MerchantDashboardResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
