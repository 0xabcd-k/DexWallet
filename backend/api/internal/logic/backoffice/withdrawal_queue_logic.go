// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"
	"github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type WithdrawalQueueLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalQueueLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalQueueLogic {
	return &WithdrawalQueueLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalQueueLogic) WithdrawalQueue(req *types.WithdrawalQueueRequest) (resp *types.WithdrawalQueueResponse, err error) {
	a, err := backoffice.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	before, err := httpapi.WithdrawalCursor(secret, req.Before)
	if err != nil {
		return nil, err
	}
	rows, next, err := l.svcCtx.Backoffice.WithdrawalQueue(l.ctx, a.Actor, l.svcCtx.Withdrawals, before, req.Limit, req.FocusIdx)
	if err != nil {
		return nil, err
	}
	cursor, err := httpapi.WithdrawalNext(secret, next)
	if err != nil {
		return nil, err
	}
	d := types.WithdrawalQueueData{NextCursor: cursor, Items: make([]types.WithdrawalQueueItem, 0, len(rows))}
	for i := range rows {
		r := &rows[i]
		order, e := httpapi.WithdrawalData(secret, r)
		if e != nil {
			return nil, e
		}
		user, e := httpapi.EncodeIdx(secret, idcodec.User, r.UserId)
		if e != nil {
			return nil, e
		}
		d.Items = append(d.Items, types.WithdrawalQueueItem{Order: order, UserIdx: user, RiskVersion: r.RiskVersion, RiskReason: r.RiskReason})
	}
	return &types.WithdrawalQueueResponse{Code: httpapi.SuccessCode, TraceId: httpapi.TraceID(l.ctx), Message: "OK", Data: d}, nil
}
