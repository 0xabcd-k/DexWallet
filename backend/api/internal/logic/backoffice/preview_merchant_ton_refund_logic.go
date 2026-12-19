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

type PreviewMerchantTonRefundLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewMerchantTonRefundLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewMerchantTonRefundLogic {
	return &PreviewMerchantTonRefundLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewMerchantTonRefundLogic) PreviewMerchantTonRefund(req *types.MerchantOrderNumberRequest) (resp *types.MerchantTonRefundPreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewMerchantTONRefund(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	e := v.Estimate
	data := types.MerchantTonRefundPreviewData{
		ExecutionEnabled: v.ExecutionEnabled, QuoteIdx: v.QuoteIdx, PrincipalUsd: v.PrincipalUSD, FeeBudgetUsd: v.FeeBudgetUSD,
		EstimatedDebitUsd: v.EstimatedDebitUSD, AvailableUsd: v.AvailableUSD, ShortfallUsd: v.ShortfallUSD,
		OrderNo: v.OrderNo, PaymentIdx: v.PaymentIdx, WalletHint: v.WalletHint,
		BalanceUsd: v.BalanceUSD, PaidTon: v.PaidTON, OriginalFeeTon: v.OriginalFeeTON, ChangeTon: v.ChangeTON, PrincipalTon: v.PrincipalTON,
		OriginalUsdPerTon: v.OriginalUSDPerTON, RefundUsdPerTon: e.Rate.String(), PrincipalValueUsd: v.PrincipalValueUSD,
		SentTon: e.Sent.String(), EstimatedGainTon: e.Gain.String(), RecipientFeeTon: e.RecipientFee.String(),
		NetworkFeeTon: e.NetworkFee.String(), NetworkFeeUsd: e.NetworkFee.Mul(e.Rate).String(),
		FeeCapTon: e.Cap.String(), FeeCapUsd: e.Cap.Mul(e.Rate).String(), ExpiresAt: e.ExpiresAt,
	}
	return &types.MerchantTonRefundPreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
