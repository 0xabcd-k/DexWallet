// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/zeromicro/go-zero/core/logx"
)

type PreviewMerchantTonUsdtRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantTonUsdtRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantTonUsdtRefundLogic {
	return &PreviewMerchantTonUsdtRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantTonUsdtRefundLogic) PreviewMerchantTonUsdtRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantTonUsdtRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantTONUSDTRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	e := v.Estimate
	data := types.MerchantTonUsdtRefundPreviewData{
		BalanceUsd: v.BalanceUSD, ExecutionEnabled: v.ExecutionEnabled, QuoteIdx: v.QuoteIdx, PrincipalUsd: v.PrincipalUSD, FeeBudgetUsd: v.FeeBudgetUSD, MaxDebitUsd: v.MaxDebitUSD, MaxShortfallUsd: v.MaxShortfallUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint, Master: chainassets.TONDepositTestMaster,
		PaidUsdt: v.PaidUSDT, OriginalFeeUsdt: v.OriginalFeeUSDT, WalletPaidTon: v.WalletPaidTON, ChangeUsdt: v.ChangeUSDT,
		PrincipalUsdt: v.PrincipalUSDT, OriginalUsdPerUsdt: v.OriginalUSDPerUSDT, RefundUsdPerUsdt: e.USDPerUSDT.String(), RefundUsdPerTon: e.USDPerTON.String(), PrincipalValueUsd: v.PrincipalValueUSD,
		NetworkFeeTon: e.NetworkFee.String(), NetworkFeeUsd: e.NetworkFee.Mul(e.USDPerTON).String(),
		AccountFundingTon: e.AccountFunding.String(), AccountFundingUsd: e.AccountFunding.Mul(e.USDPerTON).String(),
		EstimatedDebitUsd: v.EstimatedDebitUSD, AvailableUsd: v.AvailableUSD, ShortfallUsd: v.ShortfallUSD, FirstReceipt: e.FirstReceipt, ExpiresAt: e.ExpiresAt,
	}
	if v.ExecutionEnabled || v.BalanceUSD != "" {
		data.FeeCapTon = e.NetworkCap.String()
		data.FundingCapTon = e.FundingCap.String()
	}
	return &types.MerchantTonUsdtRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
