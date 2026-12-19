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

type ApplyBaseEthRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyBaseEthRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyBaseEthRefundLogic {
	return &ApplyBaseEthRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyBaseEthRefundLogic) ApplyBaseEthRefund(req *types.ApplyBaseEthRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.ApplyBaseRefund(l.ctx, domain.ApplyBaseRefund{OrderNo: req.OrderNo,
		QuoteIdx:        req.QuoteIdx,
		PaymentIdx:      req.PaymentIdx,
		BalanceUSD:      req.BalanceUsd,
		PrincipalETH:    req.PrincipalEth,
		PrincipalUSD:    req.PrincipalUsd,
		FeeCapETH:       req.FeeCapEth,
		FeeBudgetUSD:    req.FeeBudgetUsd,
		RefundUSDPerETH: req.RefundUsdPerEth,
		Reason:          req.Reason})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
