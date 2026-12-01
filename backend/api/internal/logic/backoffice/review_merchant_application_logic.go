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

type ReviewMerchantApplicationLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewMerchantApplicationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewMerchantApplicationLogic {
	return &ReviewMerchantApplicationLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewMerchantApplicationLogic) ReviewMerchantApplication(req *types.ReviewMerchantApplicationRequest) (resp *types.MerchantOnboardingResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Backoffice.ReviewApplication(l.ctx, a.Actor, req.MerchantIdx, req.Revision, req.Decision, req.Reason)
	return onboardingReply(l.ctx, l.svcCtx.Backoffice, row, err)
}
