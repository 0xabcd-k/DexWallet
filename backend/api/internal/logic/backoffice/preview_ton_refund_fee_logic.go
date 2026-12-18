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

type PreviewTonRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewTonRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewTonRefundFeeLogic {
	return &PreviewTonRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewTonRefundFeeLogic) PreviewTonRefundFee(req *types.MerchantOrderNumberRequest) (resp *types.TonRefundFeeResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewTONRefundFee(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.TonRefundFeeData{QuoteIdx: v.QuoteIdx,
		PreviousFundingTon: v.PreviousFundingTON,
		FundingCapTon:      v.FundingCapTON,
		AddedFundingTon:    v.AddedFundingTON,
		PaymentIdx:         v.PaymentIdx,
		RefundIdx:          v.RefundIdx,
		BodyHash:           v.BodyHash,
		PreviousCapTon:     v.PreviousCapTON,
		FeeCapTon:          v.FeeCapTON,
		FeeCapUsd:          v.FeeCapUSD,
		AddedTon:           v.AddedTON,
		AddedUsd:           v.AddedUSD,
		RefundUsdPerTon:    v.RefundUSDPerTON,
		ShortfallUsd:       v.ShortfallUSD,
		ExpiresAt:          v.ExpiresAt}
	return &types.TonRefundFeeResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
