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

type PreviewMerchantUsdcRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantUsdcRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantUsdcRefundLogic {
	return &PreviewMerchantUsdcRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantUsdcRefundLogic) PreviewMerchantUsdcRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantUsdcRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantUSDCRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.MerchantUsdcRefundPreviewData{
		BalanceUsd: v.BalanceUSD, ExecutionEnabled: v.ExecutionEnabled,
		QuoteIdx: v.QuoteIdx, EstimatedDebitUsd: v.EstimatedDebitUSD, ShortfallUsd: v.ShortfallUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint, PaidUsdc: v.PaidToken, OriginalFeeUsdc: v.OriginalFeeToken, PrincipalUsdc: v.PrincipalToken,
		OriginalUsdPerUsdc: v.OriginalUSDPerToken, RefundUsdPerUsdc: v.RefundUSDPerToken, RefundUsdPerSol: v.RefundUSDPerSOL,
		PrincipalValueUsd: v.PrincipalValueUSD, PrincipalUsd: v.PrincipalUSD, NetworkFeeSol: v.NetworkFeeSOL, NetworkFeeUsd: v.NetworkFeeUSD, FeeCapUsd: v.FeeCapUSD,
		FundingSol: v.FundingSOL, FundingUsd: v.FundingUSD, FundingCapUsd: v.FundingCapUSD, AvailableUsd: v.AvailableUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.MerchantUsdcRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
