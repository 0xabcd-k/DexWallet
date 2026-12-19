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

type ApplyTonUsdtRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyTonUsdtRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyTonUsdtRefundLogic {
	return &ApplyTonUsdtRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyTonUsdtRefundLogic) ApplyTonUsdtRefund(req *types.ApplyTonUsdtRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.ApplyTONRefund(l.ctx, domain.ApplyTONRefund{OrderNo: req.OrderNo,
		QuoteIdx:         req.QuoteIdx,
		PaymentIdx:       req.PaymentIdx,
		BalanceUSD:       req.BalanceUsd,
		PrincipalUSDT:    req.PrincipalUsdt,
		RefundUSDPerUSDT: req.RefundUsdPerUsdt,
		FundingCapTON:    req.FundingCapTon,
		PrincipalUSD:     req.PrincipalUsd,
		FeeCapTON:        req.FeeCapTon,
		FeeBudgetUSD:     req.FeeBudgetUsd,
		RefundUSDPerTON:  req.RefundUsdPerTon,
		Reason:           req.Reason})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
