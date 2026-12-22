// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type ChangeMerchantReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewChangeMerchantReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangeMerchantReturnLogic {
	return &ChangeMerchantReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ChangeMerchantReturnLogic) ChangeMerchantReturn(req *types.ChangeMerchantReturnRequest) (resp *types.MerchantIntegrationResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if err = s.ChangeCheckoutReturn(l.ctx, a.Actor, domain.CheckoutReturnCommand{
		MerchantIdx: req.MerchantIdx, ExpectedVersion: req.ExpectedVersion, Operation: req.Operation, TargetURL: req.TargetUrl, Reason: req.Reason,
	}); err != nil {
		return nil, err
	}
	return integrationReply(l.ctx, s, a.Actor)
}
