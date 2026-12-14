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

type ReleaseMerchantCombinedSolTokenLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReleaseMerchantCombinedSolTokenLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReleaseMerchantCombinedSolTokenLogic {
	return &ReleaseMerchantCombinedSolTokenLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReleaseMerchantCombinedSolTokenLogic) ReleaseMerchantCombinedSolToken(req *types.MerchantCombinedSolTokenReleaseRequest) (resp *types.MerchantCombinedSolTokenReservationResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	if s == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	// A retired test mint can still release its original unsigned reservation.
	if _, ok := chainassets.SolanaTokenMint(req.AssetId); !ok || req.AssetId == chainassets.SolanaDevnetUSDC {
		return nil, apperror.New(apperror.InvalidArgument, nil)
	}
	state, err := s.ReleaseCombinedSolana(l.ctx, a.Actor, req.ShareToken, req.QuoteIdx, req.AssetId)
	return httpapi.CombinedSolTokenReservationReply(l.ctx, state, err)
}
