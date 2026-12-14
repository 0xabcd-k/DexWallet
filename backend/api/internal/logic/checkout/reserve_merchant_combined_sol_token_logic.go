// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReserveMerchantCombinedSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReserveMerchantCombinedSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReserveMerchantCombinedSolTokenLogic {
	return &ReserveMerchantCombinedSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReserveMerchantCombinedSolTokenLogic) ReserveMerchantCombinedSolToken(req *types.MerchantCombinedSolReserveRequest) (resp *types.MerchantCombinedSolTokenReservationResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s, chain := l.svcCtx.Backoffice, l.svcCtx.ChainAssets
	if s == nil || chain == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	state, err := s.ReserveCombinedSolana(l.ctx, chain, a.Actor, req.ShareToken, req.QuoteIdx, req.BalanceUsd, req.FailureFeeCapUsd, chain.MerchantTestUSDTAssetID())
	return httpapi.CombinedSolTokenReservationReply(l.ctx, state, err)
}
