// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeTonRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeTonRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeTonRefundFeeLogic {
	return &AuthorizeTonRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeTonRefundFeeLogic) AuthorizeTonRefundFee(req *types.AuthorizeTonRefundFeeRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.AuthorizeTONRefundFee(l.ctx, req.OrderNo, domain.TONRefundFeeConsent{QuoteIdx: req.QuoteIdx,
		PreviousFundingTON: req.PreviousFundingTon,
		FundingCapTON:      req.FundingCapTon,
		AddedFundingTON:    req.AddedFundingTon,
		PaymentIdx:         req.PaymentIdx,
		RefundIdx:          req.RefundIdx,
		BodyHash:           req.BodyHash,
		PreviousCapTON:     req.PreviousCapTon,
		FeeCapTON:          req.FeeCapTon,
		FeeCapUSD:          req.FeeCapUsd,
		AddedTON:           req.AddedTon,
		AddedUSD:           req.AddedUsd,
		RefundUSDPerTON:    req.RefundUsdPerTon})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
