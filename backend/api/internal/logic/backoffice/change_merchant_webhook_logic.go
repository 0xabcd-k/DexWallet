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

type ChangeMerchantWebhookLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewChangeMerchantWebhookLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ChangeMerchantWebhookLogic {
	return &ChangeMerchantWebhookLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ChangeMerchantWebhookLogic) ChangeMerchantWebhook(req *types.MerchantWebhookCommand) (resp *types.MerchantWebhookResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if err = s.ChangeWebhook(l.ctx, a.Actor, domain.WebhookCommand{MerchantIdx: req.MerchantIdx, ExpectedVersion: req.ExpectedVersion, Operation: req.Operation, Endpoint: req.Endpoint, Reason: req.Reason, EventIdx: req.EventIdx, ExpectedAttempts: req.ExpectedAttempts}); err != nil {
		return nil, err
	}
	return webhookReply(l.ctx, s, a.Actor, 1, "")
}
