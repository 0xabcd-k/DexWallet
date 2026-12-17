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

type AuthorizeBaseRefundFeeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeBaseRefundFeeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeBaseRefundFeeLogic {
	return &AuthorizeBaseRefundFeeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeBaseRefundFeeLogic) AuthorizeBaseRefundFee(req *types.AuthorizeBaseRefundFeeRequest) (resp *types.MerchantOrderResponse, err error) {
	s := l.svcCtx.Backoffice
	row, err := s.AuthorizeBaseRefundFee(l.ctx, req.OrderNo, domain.BaseRefundFeeConsent{QuoteIdx: req.QuoteIdx,
		PaymentIdx:      req.PaymentIdx,
		RefundIdx:       req.RefundIdx,
		PayoutHash:      req.PayoutHash,
		PreviousCapETH:  req.PreviousCapEth,
		FeeCapETH:       req.FeeCapEth,
		FeeCapUSD:       req.FeeCapUsd,
		AddedETH:        req.AddedEth,
		AddedUSD:        req.AddedUsd,
		RefundUSDPerETH: req.RefundUsdPerEth})
	return httpapi.OrderReply(l.ctx, s, row, err)
}
