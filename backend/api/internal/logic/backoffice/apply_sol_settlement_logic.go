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

type ApplySolSettlementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplySolSettlementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplySolSettlementLogic {
	return &ApplySolSettlementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplySolSettlementLogic) ApplySolSettlement(req *types.ApplySolSettlementRequest) (resp *types.SolSettlementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.ApplySolSettlement(l.ctx, a.Actor, req.SettlementIdx, domain.SettlementConsent{FeePolicy: req.FeePolicy, FundingCapSOL: req.FundingCapSol, EstimatedFundingTON: req.EstimatedFundingTon})
	if err != nil {
		return nil, err
	}
	return settlementReply(l.ctx, svc, v)
}
