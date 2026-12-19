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

type PreviewMerchantSolRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantSolRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantSolRefundLogic {
	return &PreviewMerchantSolRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantSolRefundLogic) PreviewMerchantSolRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantSolRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantSolRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.MerchantSolRefundPreviewData{
		BalanceUsd: v.BalanceUSD, ExecutionEnabled: v.ExecutionEnabled,
		QuoteIdx: v.QuoteIdx, PrincipalUsd: v.PrincipalUSD, OrderIdx: v.OrderIdx, PaymentIdx: v.PaymentIdx, OrderNo: v.OrderNo, AmountUsd: v.AmountUSD, WalletHint: v.WalletHint,
		PaidSol: v.PaidSOL, PrincipalSol: v.PrincipalSOL, OriginalGasSol: v.OriginalGasSOL, OriginalUsdPerSol: v.OriginalUSDPerSOL,
		RefundUsdPerSol: v.RefundUSDPerSOL, PrincipalValueUsd: v.PrincipalValueUSD, NetworkFeeSol: v.NetworkFeeSOL, NetworkFeeUsd: v.NetworkFeeUSD,
		FeeCapUsd: v.FeeCapUSD, EstimatedDebitUsd: v.EstimatedDebitUSD, AvailableUsd: v.AvailableUSD, ShortfallUsd: v.ShortfallUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.MerchantSolRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
