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

type ApiGetMerchantOrderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApiGetMerchantOrderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApiGetMerchantOrderLogic {
	return &ApiGetMerchantOrderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApiGetMerchantOrderLogic) ApiGetMerchantOrder(req *types.MerchantOrderNumberRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.FindOrder(l.ctx, req.OrderNo)
	return httpapi.OrderReply(l.ctx, s, row, err)
}
