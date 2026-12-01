// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/zeromicro/go-zero/core/logx"
)

type PayMerchantBalanceLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPayMerchantBalanceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PayMerchantBalanceLogic {
	return &PayMerchantBalanceLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PayMerchantBalanceLogic) PayMerchantBalance(req *types.PayMerchantBalanceRequest) (resp *types.MerchantCheckoutResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, err := s.PayBalance(l.ctx, a.Actor, req.ShareToken, req.OrderIdx, req.AmountUsd)
	return httpapi.CheckoutReply(l.ctx, s, l.svcCtx.ChainAssets, a, row, err)
}
