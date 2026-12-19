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

type ApplyTonRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyTonRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyTonRefundLogic {
	return &ApplyTonRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyTonRefundLogic) ApplyTonRefund(req *types.ApplyTonRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.ApplyTONRefund(l.ctx, domain.ApplyTONRefund{OrderNo: req.OrderNo,
		QuoteIdx:        req.QuoteIdx,
		PaymentIdx:      req.PaymentIdx,
		BalanceUSD:      req.BalanceUsd,
		PrincipalTON:    req.PrincipalTon,
		PrincipalUSD:    req.PrincipalUsd,
		FeeCapTON:       req.FeeCapTon,
		FeeBudgetUSD:    req.FeeBudgetUsd,
		RefundUSDPerTON: req.RefundUsdPerTon,
		Reason:          req.Reason})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
