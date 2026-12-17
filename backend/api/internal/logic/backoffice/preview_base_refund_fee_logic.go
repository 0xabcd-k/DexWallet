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

type PreviewBaseRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPreviewBaseRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PreviewBaseRefundFeeLogic {
	return &PreviewBaseRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PreviewBaseRefundFeeLogic) PreviewBaseRefundFee(req *types.MerchantOrderNumberRequest) (resp *types.BaseRefundFeeResponse, err error) {
	v, err := l.svcCtx.Backoffice.PreviewBaseRefundFee(l.ctx, l.svcCtx.ChainAssets, req.OrderNo)
	if err != nil {
		return nil, err
	}
	data := types.BaseRefundFeeData{QuoteIdx: v.QuoteIdx,
		PaymentIdx:      v.PaymentIdx,
		RefundIdx:       v.RefundIdx,
		PayoutHash:      v.PayoutHash,
		PreviousCapEth:  v.PreviousCapETH,
		FeeCapEth:       v.FeeCapETH,
		FeeCapUsd:       v.FeeCapUSD,
		AddedEth:        v.AddedETH,
		AddedUsd:        v.AddedUSD,
		RefundUsdPerEth: v.RefundUSDPerETH,
		ShortfallUsd:    v.ShortfallUSD,
		ExpiresAt:       v.ExpiresAt}
	return &types.BaseRefundFeeResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
