// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ReserveMerchantCombinedSolLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReserveMerchantCombinedSolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReserveMerchantCombinedSolLogic {
	return &ReserveMerchantCombinedSolLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReserveMerchantCombinedSolLogic) ReserveMerchantCombinedSol(req *types.MerchantCombinedSolReserveRequest) (resp *types.MerchantCombinedSolReservationResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.Backoffice == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	state, err := l.svcCtx.Backoffice.ReserveCombinedSolana(l.ctx, l.svcCtx.ChainAssets, a.Actor, req.ShareToken, req.QuoteIdx, req.BalanceUsd, req.FailureFeeCapUsd, chainassets.SolanaDevnetSOL)
	return httpapi.CombinedSolReservationReply(l.ctx, state, err)
}
