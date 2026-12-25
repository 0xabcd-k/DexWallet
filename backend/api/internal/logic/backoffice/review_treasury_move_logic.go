// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReviewTreasuryMoveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewTreasuryMoveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewTreasuryMoveLogic {
	return &ReviewTreasuryMoveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewTreasuryMoveLogic) ReviewTreasuryMove(req *types.ReviewTreasuryMoveRequest) (resp *types.TreasuryMoveResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx
	row, err := s.Backoffice.ReviewTreasuryMove(l.ctx, a.Actor, domain.MoveDecision{Idx: req.Idx, ExpectedState: req.ExpectedState, Decision: req.Decision, Reason: req.Reason}, treasuryAddresses(s.Config, chainassets.SolanaDevnet), s.ChainAssets)
	if err != nil {
		return nil, err
	}
	v, err := moveData(s.Backoffice, a.Actor, row)
	if err != nil {
		return nil, err
	}
	return &types.TreasuryMoveResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: v}, nil
}
