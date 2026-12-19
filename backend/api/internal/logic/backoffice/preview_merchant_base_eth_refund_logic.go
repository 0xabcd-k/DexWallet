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

type PreviewMerchantBaseEthRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantBaseEthRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantBaseEthRefundLogic {
	return &PreviewMerchantBaseEthRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantBaseEthRefundLogic) PreviewMerchantBaseEthRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantBaseEthRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantBaseETHRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.MerchantBaseEthRefundPreviewData{
		ExecutionEnabled: v.ExecutionEnabled, BalanceUsd: v.BalanceUSD,
		QuoteIdx: v.QuoteIdx, PrincipalUsd: v.PrincipalUSD, FeeBudgetUsd: v.FeeBudgetUSD, AvailableUsd: v.AvailableUSD, EstimatedDebitUsd: v.EstimatedDebitUSD, ShortfallUsd: v.ShortfallUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint,
		PaidEth: v.PaidETH, OriginalFeeEth: v.OriginalFeeETH, ChangeEth: v.ChangeETH, PrincipalEth: v.PrincipalETH,
		OriginalUsdPerEth: v.OriginalUSDPerETH, RefundUsdPerEth: v.RefundUSDPerETH, PrincipalValueUsd: v.PrincipalValueUSD,
		NetworkFeeEth: v.Fee.EstimateETH, NetworkFeeUsd: v.Fee.EstimateUSD, FeeCapEth: v.Fee.BudgetETH, FeeCapUsd: v.Fee.BudgetUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.MerchantBaseEthRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
