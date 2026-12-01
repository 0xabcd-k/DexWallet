// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package merchantapi

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ApiCloseMerchantOrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApiCloseMerchantOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApiCloseMerchantOrderLogic {
	return &ApiCloseMerchantOrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApiCloseMerchantOrderLogic) ApiCloseMerchantOrder(req *types.MerchantOrderNumberRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.CloseOrder(l.ctx, req.OrderNo)
	return httpapi.OrderReply(l.ctx, s, row, err)
}
