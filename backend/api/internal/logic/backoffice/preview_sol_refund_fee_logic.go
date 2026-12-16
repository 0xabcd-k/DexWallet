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

type PreviewSolRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewSolRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewSolRefundFeeLogic {
	return &PreviewSolRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewSolRefundFeeLogic) PreviewSolRefundFee(req *types.MerchantOrderNumberRequest) (resp *types.SolRefundFeePreviewResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewSolRefundFee(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.SolRefundFeePreviewData{
		AddedFundingSol: v.AddedFundingSOL, AddedFundingUsd: v.AddedFundingUSD, FundingCapSol: v.FundingCapSOL, FundingCapUsd: v.FundingCapUSD,
		QuoteIdx: v.QuoteIdx, RefundIdx: v.RefundIdx, PayoutSignature: v.PayoutSignature, RefundUsdPerSol: v.RefundUSDPerSOL,
		RemainingSol: v.RemainingSOL, RetryFeeSol: v.RetryFeeSOL, AddedSol: v.AddedSOL, AddedUsd: v.AddedUSD,
		FeeCapSol: v.FeeCapSOL, FeeCapUsd: v.FeeCapUSD, AvailableUsd: v.AvailableUSD, ShortfallUsd: v.ShortfallUSD, ExpiresAt: v.ExpiresAt,
	}
	return &types.SolRefundFeePreviewResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
