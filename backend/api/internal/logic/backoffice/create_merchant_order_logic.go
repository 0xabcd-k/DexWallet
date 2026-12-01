// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateMerchantOrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateMerchantOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateMerchantOrderLogic {
	return &CreateMerchantOrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreateMerchantOrderLogic) CreateMerchantOrder(req *types.CreateMerchantOrderRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.CreateOrder(l.ctx, httpapi.OrderInput(req), l.svcCtx.Config.Transfer)
	return httpapi.OrderReply(l.ctx, s, row, err)
}
