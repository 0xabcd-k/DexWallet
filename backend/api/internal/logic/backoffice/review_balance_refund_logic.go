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

type ReviewBalanceRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReviewBalanceRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReviewBalanceRefundLogic {
	return &ReviewBalanceRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReviewBalanceRefundLogic) ReviewBalanceRefund(req *types.ReviewBalanceRefundRequest) (resp *types.BalanceRefundResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	row, err := s.ReviewBalanceRefund(l.ctx, a.Actor, domain.ReviewRefund{RefundIdx: req.RefundIdx, PaymentIdx: req.PaymentIdx, AmountUSD: req.AmountUsd, Decision: req.Decision, Reason: req.Reason})
	if err != nil {
		return nil, err
	}
	v, err := balanceRefundData(s, row)
	if err != nil {
		return nil, err
	}
	return &types.BalanceRefundResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: v}, nil
}
