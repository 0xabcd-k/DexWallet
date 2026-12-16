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

type AuthorizeSolRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeSolRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeSolRefundFeeLogic {
	return &AuthorizeSolRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeSolRefundFeeLogic) AuthorizeSolRefundFee(req *types.AuthorizeSolRefundFeeRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.AuthorizeSolRefundFee(l.ctx, req.OrderNo, domain.SolRefundFeeConsent{
		AddedFundingSOL: req.AddedFundingSol, AddedFundingUSD: req.AddedFundingUsd, FundingCapSOL: req.FundingCapSol, FundingCapUSD: req.FundingCapUsd,
		QuoteIdx: req.QuoteIdx, RefundIdx: req.RefundIdx, PayoutSignature: req.PayoutSignature, RefundUSDPerSOL: req.RefundUsdPerSol,
		AddedSOL: req.AddedSol, AddedUSD: req.AddedUsd, FeeCapSOL: req.FeeCapSol, FeeCapUSD: req.FeeCapUsd,
	})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
