// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantBaseUsdcRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantBaseUsdcRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantBaseUsdcRefundLogic {
	return &PreviewMerchantBaseUsdcRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantBaseUsdcRefundLogic) PreviewMerchantBaseUsdcRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantBaseUsdcRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantBaseUSDCRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.MerchantBaseUsdcRefundPreviewData{
		ExecutionEnabled: v.ExecutionEnabled, Contract: v.Contract, QuoteIdx: v.QuoteIdx,
		BalanceUsd: v.BalanceUSD, PrincipalUsd: v.PrincipalUSD, FeeBudgetUsd: v.FeeBudgetUSD,
		ShortfallUsd: v.ShortfallUSD, AvailableUsd: v.AvailableUSD, EstimatedDebitUsd: v.EstimatedDebitUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint,
		PaidUsdc: v.PaidUSDC, OriginalFeeUsdc: v.OriginalFeeUSDC, ChangeUsdc: v.ChangeUSDC, PrincipalUsdc: v.PrincipalUSDC,
		OriginalUsdPerUsdc: v.OriginalUSDPerUSDC, RefundUsdPerUsdc: v.RefundUSDPerUSDC, RefundUsdPerEth: v.RefundUSDPerETH, PrincipalValueUsd: v.PrincipalValueUSD,
		NetworkFeeEth: v.Fee.EstimateETH, NetworkFeeUsd: v.Fee.EstimateUSD, FeeCapEth: v.Fee.BudgetETH, FeeCapUsd: v.Fee.BudgetUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.MerchantBaseUsdcRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
