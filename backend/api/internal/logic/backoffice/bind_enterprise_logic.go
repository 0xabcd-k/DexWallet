// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type BindEnterpriseLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBindEnterpriseLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BindEnterpriseLogic {
	return &BindEnterpriseLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BindEnterpriseLogic) BindEnterprise(req *types.BindEnterpriseRequest) (resp *types.MerchantOnboardingResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Backoffice.BindEnterprise(l.ctx, a.Actor, req.AccountIdx, req.Reason)
	return onboardingReply(l.ctx, l.svcCtx.Backoffice, row, err)
}
