// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReserveMerchantTonFeesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReserveMerchantTonFeesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReserveMerchantTonFeesLogic {
	return &ReserveMerchantTonFeesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReserveMerchantTonFeesLogic) ReserveMerchantTonFees(req *types.MerchantTonReserveRequest) (resp *types.MerchantTonFeeStateResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.Backoffice == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	state, err := l.svcCtx.Backoffice.ReserveMerchantTONFees(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.QuoteIdx, backoffice.TONFeeConsent{BalanceUSD: req.BalanceUsd, AssetID: req.AssetId, FailureUSD: req.FailureBudgetUsd, ChangeUSD: req.ChangeBudgetUsd})
	if err != nil {
		return nil, err
	}
	return &types.MerchantTonFeeStateResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.MerchantTonFeeStateData{QuoteIdx: req.QuoteIdx, State: state.State, ExpiresAt: state.ExpiresAt}}, nil
}
