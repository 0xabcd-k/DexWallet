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

type SaveMerchantApplicationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSaveMerchantApplicationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SaveMerchantApplicationLogic {
	return &SaveMerchantApplicationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *SaveMerchantApplicationLogic) SaveMerchantApplication(req *types.SaveMerchantApplicationRequest) (resp *types.MerchantOnboardingResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Backoffice.SaveApplication(l.ctx, a.Actor, req.EnterpriseIdx, req.Revision, req.Operation, domain.MerchantDetails(req.Details))
	return onboardingReply(l.ctx, l.svcCtx.Backoffice, row, err)
}
