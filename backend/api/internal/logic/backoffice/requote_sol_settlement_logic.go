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

type RequoteSolSettlementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRequoteSolSettlementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RequoteSolSettlementLogic {
	return &RequoteSolSettlementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RequoteSolSettlementLogic) RequoteSolSettlement(req *types.RequoteSolSettlementRequest) (resp *types.SolSettlementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.RequoteSolSettlement(l.ctx, a.Actor, l.svcCtx.ChainAssets, req.SettlementIdx, req.PreviousQuoteIdx)
	if err != nil {
		return nil, err
	}
	return settlementReply(l.ctx, svc, v)
}
