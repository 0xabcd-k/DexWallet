// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/idcodec"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type WithdrawalDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalDetailLogic {
	return &WithdrawalDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalDetailLogic) WithdrawalDetail(req *types.TaskRequest) (resp *types.WithdrawalResponse, err error) {
	a, err := httpapi.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	id, err := httpapi.DecodeIdx(secret, idcodec.Withdrawal, req.Idx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Withdrawals.Detail(l.ctx, a.Actor.UserID, id)
	return httpapi.WithdrawalReply(l.ctx, secret, row, err)
}
