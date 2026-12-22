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

type OwnSolSettlementsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnSolSettlementsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnSolSettlementsLogic {
	return &OwnSolSettlementsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnSolSettlementsLogic) OwnSolSettlements(req *types.MerchantSettlementListRequest) (resp *types.SolSettlementListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.OwnSolSettlements(l.ctx, a.Actor, req.Page, req.SettlementIdx)
	if err != nil {
		return nil, err
	}
	return settlementListReply(l.ctx, svc, v)
}
