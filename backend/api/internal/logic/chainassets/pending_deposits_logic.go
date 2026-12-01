// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package chainassets

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/apperror"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PendingDepositsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPendingDepositsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PendingDepositsLogic {
	return &PendingDepositsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PendingDepositsLogic) PendingDeposits(req *types.PendingDepositsRequest) (resp *types.PendingDepositsResponse, err error) {
	auth, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	if l.svcCtx.DepositConfirmations == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	rows, next, err := l.svcCtx.DepositConfirmations.PendingSelf(l.ctx, auth.Actor.UserID, req.Before)
	if err != nil {
		return nil, err
	}
	data := types.PendingDepositsData{Items: make([]types.PendingDeposit, 0, len(rows)), NextCursor: next}
	for _, row := range rows {
		data.Items = append(data.Items, types.PendingDeposit{
			QuoteIdx: row.QuoteIdx, OrderIdx: row.OrderIdx, AssetId: row.AssetID,
			TargetUsd: row.TargetUSD, State: row.State, ConfirmedAt: row.ConfirmedAt.UnixMilli(),
		})
	}
	return &types.PendingDepositsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
