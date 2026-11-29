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

type WithdrawalReviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalReviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalReviewLogic {
	return &WithdrawalReviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalReviewLogic) WithdrawalReview(req *types.RewardTransferReviewRequest) (resp *types.WithdrawalResponse, err error) {
	a, err := backoffice.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	id, err := httpapi.DecodeIdx(secret, idcodec.Withdrawal, req.Idx)
	if err != nil {
		return nil, err
	}
	row, err := l.svcCtx.Backoffice.ReviewWithdrawal(l.ctx, a.Actor, l.svcCtx.Withdrawals, id, req.Decision, req.Reason)
	return httpapi.WithdrawalReply(l.ctx, secret, row, err)
}
