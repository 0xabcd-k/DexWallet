// Code scaffolded by goctl. Safe to edit.
package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/transfer"
	model "github.com/0xabcd-k/DexWallet/backend/model/transfer"
)

type CreateLimitPlanLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateLimitPlanLogic(ctx context.Context, s *svc.ServiceContext) *CreateLimitPlanLogic {
	return &CreateLimitPlanLogic{ctx, s}
}
func (l *CreateLimitPlanLogic) CreateLimitPlan(req *types.CreateLimitPlanRequest) (*types.LimitPlanResponse, error) {
	a, err := backoffice.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}

	draft, err := parseLimitDraft(types.LimitPlanDraft{
		Name: req.Name, MinAmount: req.MinAmount, MaxAmount: req.MaxAmount, DailyOutgoingLimit: req.DailyOutgoingLimit,
	})
	if err != nil {
		return nil, err
	}
	draft.RequestKey = req.RequestKey
	p, err := l.svcCtx.Backoffice.CreateLimitPlan(l.ctx, a.Actor, draft)
	if err != nil {
		return nil, err
	}
	data, err := httpapi.LimitPlanData(l.svcCtx.Config.IDSecret, p)
	if err != nil {
		return nil, err
	}
	return &types.LimitPlanResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil

}

func parseLimitDraft(draft types.LimitPlanDraft) (model.TransferLimitPlan, error) {
	p := model.TransferLimitPlan{Name: draft.Name}
	var err error
	p.MinAmount, err = transfer.ParseAmount(draft.MinAmount)
	if err != nil {
		return p, err
	}
	p.MaxAmount, err = transfer.ParseAmount(draft.MaxAmount)
	if err != nil {
		return p, err
	}
	p.DailyOutgoingLimit, err = transfer.ParseAmount(draft.DailyOutgoingLimit)
	return p, err
}
