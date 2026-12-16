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

type ApplyBalanceRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyBalanceRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyBalanceRefundLogic {
	return &ApplyBalanceRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyBalanceRefundLogic) ApplyBalanceRefund(req *types.ApplyBalanceRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.ApplyBalanceRefund(l.ctx, domain.ApplyRefund{OrderNo: req.OrderNo, PaymentIdx: req.PaymentIdx, AmountUSD: req.AmountUsd, Attempt: req.Attempt, Reason: req.Reason})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
