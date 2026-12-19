// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ApplyTestUsdtRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewApplyTestUsdtRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ApplyTestUsdtRefundLogic {
	return &ApplyTestUsdtRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ApplyTestUsdtRefundLogic) ApplyTestUsdtRefund(req *types.ApplyTestUsdtRefundRequest) (resp *types.MerchantOrderResponse, err error) {
	if req.TestUsdtAssetId == "" || req.TestUsdtAssetId != l.svcCtx.ChainAssets.MerchantTestUSDTAssetID() {
		return nil, apperror.New(apperror.Conflict, nil)
	}
	s := l.svcCtx.Backoffice
	row, err := s.ApplySolRefund(l.ctx, domain.ApplySolRefund{
		BalanceUSD: req.BalanceUsd, OrderNo: req.OrderNo, PaymentIdx: req.PaymentIdx, QuoteIdx: req.QuoteIdx, Reason: req.Reason,
		TokenAssetID: req.TestUsdtAssetId, PrincipalToken: req.PrincipalTestUsdt, RefundUSDPerToken: req.RefundUsdPerTestUsdt,
		PrincipalUSD: req.PrincipalUsd, RefundUSDPerSOL: req.RefundUsdPerSol, FeeCapSOL: req.FeeCapSol, FeeCapUSD: req.FeeCapUsd,
		FundingCapSOL: req.FundingCapSol, FundingCapUSD: req.FundingCapUsd,
	})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
