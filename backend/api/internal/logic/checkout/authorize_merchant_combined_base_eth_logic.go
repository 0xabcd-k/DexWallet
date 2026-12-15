// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeMerchantCombinedBaseEthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeMerchantCombinedBaseEthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeMerchantCombinedBaseEthLogic {
	return &AuthorizeMerchantCombinedBaseEthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeMerchantCombinedBaseEthLogic) AuthorizeMerchantCombinedBaseEth(req *types.AuthorizeMerchantSolRequest) (resp *types.MerchantCheckoutResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	row, err := s.AuthorizeCombinedBase(l.ctx, l.svcCtx.ChainAssets, a.Actor, chainassets.BaseSepoliaETH, req.ShareToken, req.QuoteIdx, req.UserSignature, chainassets.BaseGasConsent{PaymentUSD: req.BasePaymentCapUsd, ChangeUSD: req.BaseChangeCapUsd})
	return httpapi.CheckoutReply(l.ctx, s, l.svcCtx.ChainAssets, a, row, err)
}
