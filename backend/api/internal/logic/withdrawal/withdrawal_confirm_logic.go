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

type WithdrawalConfirmLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalConfirmLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalConfirmLogic {
	return &WithdrawalConfirmLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalConfirmLogic) WithdrawalConfirm(req *types.WithdrawalConfirmRequest) (resp *types.WithdrawalResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	id, err := httpapi.DecodeIdx(secret, idcodec.Withdrawal, req.Idx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Withdrawals.ConfirmOrder(l.ctx, a.Actor, id, req.FailureFeeRule, req.StorageFundingRule)
	return httpapi.WithdrawalReply(l.ctx, secret, row, err)
}
