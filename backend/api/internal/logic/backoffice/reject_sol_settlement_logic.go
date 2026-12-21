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

type RejectSolSettlementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRejectSolSettlementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RejectSolSettlementLogic {
	return &RejectSolSettlementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RejectSolSettlementLogic) RejectSolSettlement(req *types.RejectSolSettlementRequest) (resp *types.SolSettlementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.RejectSolSettlement(l.ctx, a.Actor, req.SettlementIdx, domain.SettlementReview{QuoteIdx: req.QuoteIdx, ExpectedState: req.ExpectedState, PayoutSignature: req.PayoutSignature, Reason: req.Reason})
	if err != nil {
		return nil, err
	}
	return settlementReply(l.ctx, svc, v)
}
