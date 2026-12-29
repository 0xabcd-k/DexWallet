// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewLimitPlanLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewLimitPlanLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewLimitPlanLogic {
	return &PreviewLimitPlanLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewLimitPlanLogic) PreviewLimitPlan(req *types.PreviewLimitPlanRequest) (resp *types.LimitPlanPreviewResponse, err error) {
	a, err := backoffice.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	baseID, err := httpapi.DecodeIdx(secret, idcodec.TransferLimitPlan, req.BasePlanIdx)
	if err != nil {
		return nil, err
	}
	draft, err := parseLimitDraft(req.Candidate)
	if err != nil {
		return nil, err
	}
	preview, err := l.svcCtx.Backoffice.PreviewLimitPlan(l.ctx, a.Actor, baseID, draft)
	if err != nil {
		return nil, err
	}
	base, err := httpapi.LimitPlanData(secret, preview.BasePlan)
	if err != nil {
		return nil, err
	}
	candidate := preview.Candidate
	return &types.LimitPlanPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.LimitPlanPreviewData{BasePlan: base, BaseUserCount: preview.BaseUserCount, Candidate: types.LimitPlanDraft{
			Name: candidate.Name, MinAmount: candidate.MinAmount.StringFixed(2), MaxAmount: candidate.MaxAmount.StringFixed(2),
			DailyOutgoingLimit: candidate.DailyOutgoingLimit.StringFixed(2),
		}},
	}, nil
}
