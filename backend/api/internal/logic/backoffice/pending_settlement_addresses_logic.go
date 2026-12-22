// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type PendingSettlementAddressesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPendingSettlementAddressesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PendingSettlementAddressesLogic {
	return &PendingSettlementAddressesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PendingSettlementAddressesLogic) PendingSettlementAddresses(req *types.MerchantApplicationListRequest) (resp *types.PendingSettlementAddressesResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.PendingSettlementAddresses(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items, err := addressItems(s, rows)
	if err != nil {
		return nil, err
	}
	return &types.PendingSettlementAddressesResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.PendingSettlementAddressesData{Items: items}}, nil
}
