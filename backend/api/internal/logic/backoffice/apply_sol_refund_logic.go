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

type ApplySolRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplySolRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplySolRefundLogic {
	return &ApplySolRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplySolRefundLogic) ApplySolRefund(req *types.ApplySolRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.ApplySolRefund(l.ctx, domain.ApplySolRefund{BalanceUSD: req.BalanceUsd, OrderNo: req.OrderNo, PaymentIdx: req.PaymentIdx, QuoteIdx: req.QuoteIdx, PrincipalSOL: req.PrincipalSol, PrincipalUSD: req.PrincipalUsd, FeeCapSOL: req.FeeCapSol, FeeCapUSD: req.FeeCapUsd, RefundUSDPerSOL: req.RefundUsdPerSol, Reason: req.Reason})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
