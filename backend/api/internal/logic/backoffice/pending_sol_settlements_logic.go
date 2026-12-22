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

type PendingSolSettlementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPendingSolSettlementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PendingSolSettlementsLogic {
	return &PendingSolSettlementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PendingSolSettlementsLogic) PendingSolSettlements(req *types.MerchantApplicationListRequest) (resp *types.SolSettlementListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.PendingSolSettlements(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	return settlementListReply(l.ctx, svc, v)
}
