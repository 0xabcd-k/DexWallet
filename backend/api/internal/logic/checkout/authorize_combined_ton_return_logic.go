// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type AuthorizeCombinedTonReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAuthorizeCombinedTonReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AuthorizeCombinedTonReturnLogic {
	return &AuthorizeCombinedTonReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AuthorizeCombinedTonReturnLogic) AuthorizeCombinedTonReturn(req *types.CombinedTonReturnRequest) (resp *types.CombinedTonReturnsResponse, err error) {
	actor, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	service := l.svcCtx.Backoffice
	if service == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	if err = service.AuthorizeCombinedTONReturn(l.ctx, actor.Actor, req.ShareToken, req.FeeQuoteIdx, backoffice.TONReturnConsent{
		IncomingHash: req.IncomingHash, FeeCapUSD: req.FeeCapUsd, Rule: req.FeeRule, AmountUSDT: req.AmountUsdt, ReserveCapNano: req.ReserveCapNano,
	}); err != nil {
		return nil, err
	}
	return tonRefundList(l.ctx, service, actor.Actor.UserID, req.ShareToken)
}
