// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type WithdrawalListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalListLogic {
	return &WithdrawalListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalListLogic) WithdrawalList(req *types.DrawListRequest) (resp *types.WithdrawalListResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	before, err := httpapi.WithdrawalCursor(secret, req.Before)
	if err != nil {
		return nil, err
	}
	rows, next, err := l.svcCtx.Withdrawals.Page(l.ctx, a.Actor.UserID, before, req.Limit)
	if err != nil {
		return nil, err
	}
	cursor, err := httpapi.WithdrawalNext(secret, next)
	if err != nil {
		return nil, err
	}
	d := types.WithdrawalListData{NextCursor: cursor, Items: make([]types.WithdrawalData, 0, len(rows))}
	for i := range rows {
		r := &rows[i]
		order, e := httpapi.WithdrawalData(secret, r)
		if e != nil {
			return nil, e
		}
		d.Items = append(d.Items, order)
	}
	return &types.WithdrawalListResponse{Code: httpapi.SuccessCode, TraceId: httpapi.TraceID(l.ctx), Message: "OK", Data: d}, nil
}
