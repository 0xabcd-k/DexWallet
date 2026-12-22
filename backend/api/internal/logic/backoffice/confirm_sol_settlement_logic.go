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

type ConfirmSolSettlementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewConfirmSolSettlementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ConfirmSolSettlementLogic {
	return &ConfirmSolSettlementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ConfirmSolSettlementLogic) ConfirmSolSettlement(req *types.ConfirmSolSettlementRequest) (resp *types.SolSettlementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.ConfirmSolSettlement(l.ctx, a.Actor, req.SettlementIdx, req.QuoteIdx, domain.SettlementConsent{FeePolicy: req.FeePolicy, FundingCapSOL: req.FundingCapSol, EstimatedFundingTON: req.EstimatedFundingTon})
	if err != nil {
		return nil, err
	}
	return settlementReply(l.ctx, svc, v)
}
