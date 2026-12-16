// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReviewSolRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewSolRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewSolRefundLogic {
	return &ReviewSolRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewSolRefundLogic) ReviewSolRefund(req *types.ReviewSolRefundRequest) (resp *types.SolRefundResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.ReviewSolRefund(l.ctx, a.Actor, domain.ReviewSolRefund{RefundIdx: req.RefundIdx, PaymentIdx: req.PaymentIdx, ExpectedState: req.ExpectedState, Decision: req.Decision, Reason: req.Reason})
	if err != nil {
		return nil, err
	}
	v, err := solRefundData(s, row)
	if err != nil {
		return nil, err
	}
	return &types.SolRefundResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: v}, nil
}
