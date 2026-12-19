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

type PreviewMerchantTestUsdtRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantTestUsdtRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantTestUsdtRefundLogic {
	return &PreviewMerchantTestUsdtRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantTestUsdtRefundLogic) PreviewMerchantTestUsdtRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantTestUsdtRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantTestUSDTRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.MerchantTestUsdtRefundPreviewData{
		BalanceUsd: v.BalanceUSD, ExecutionEnabled: v.ExecutionEnabled, QuoteIdx: v.QuoteIdx, EstimatedDebitUsd: v.EstimatedDebitUSD, ShortfallUsd: v.ShortfallUSD,
		AvailableUsd: v.AvailableUSD, PrincipalUsd: v.PrincipalUSD, FeeCapUsd: v.FeeCapUSD, FundingCapUsd: v.FundingCapUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint, TestUsdtAssetId: v.AssetID,
		PaidTestUsdt: v.PaidToken, OriginalFeeTestUsdt: v.OriginalFeeToken, PrincipalTestUsdt: v.PrincipalToken,
		OriginalUsdPerTestUsdt: v.OriginalUSDPerToken, RefundUsdPerTestUsdt: v.RefundUSDPerToken, RefundUsdPerSol: v.RefundUSDPerSOL,
		PrincipalValueUsd: v.PrincipalValueUSD, NetworkFeeSol: v.NetworkFeeSOL, NetworkFeeUsd: v.NetworkFeeUSD,
		FundingSol: v.FundingSOL, FundingUsd: v.FundingUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.MerchantTestUsdtRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
