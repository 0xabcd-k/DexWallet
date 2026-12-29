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

type PreviewUserLimitPlanLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewUserLimitPlanLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewUserLimitPlanLogic {
	return &PreviewUserLimitPlanLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewUserLimitPlanLogic) PreviewUserLimitPlan(req *types.PreviewUserLimitPlanRequest) (resp *types.UserLimitPlanPreviewResponse, err error) {
	a, err := backoffice.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	userID, err := httpapi.DecodeIdx(secret, idcodec.User, req.Idx)
	if err != nil {
		return nil, err
	}
	planID, err := httpapi.DecodeIdx(secret, idcodec.TransferLimitPlan, req.PlanIdx)
	if err != nil {
		return nil, err
	}
	preview, err := l.svcCtx.Backoffice.PreviewUserLimitPlan(l.ctx, a.Actor, userID, planID)
	if err != nil {
		return nil, err
	}
	current, err := httpapi.PolicyData(secret, preview.Current)
	if err != nil {
		return nil, err
	}
	proposed, err := httpapi.LimitPlanData(secret, preview.Proposed)
	if err != nil {
		return nil, err
	}
	return &types.UserLimitPlanPreviewResponse{
		Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.UserLimitPlanPreviewData{Current: current, Proposed: proposed, RemainingAfter: preview.RemainingAfter,
			MaxBefore: preview.MaxBefore, MaxAfter: preview.MaxAfter},
	}, nil
}
