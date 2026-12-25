// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreditSolDepositLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreditSolDepositLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreditSolDepositLogic {
	return &CreditSolDepositLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreditSolDepositLogic) CreditSolDeposit(req *types.CreditSolDepositRequest) (resp *types.CreditSolDepositResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	v, err := l.svcCtx.Backoffice.CreditSolDeposit(l.ctx, a.Actor, domain.SolCreditRequest{
		Idx: req.Idx, OrderIdx: req.OrderIdx, UserIdx: req.UserIdx, AmountUSD: req.AmountUsd,
		Signature: req.Signature, Revision: req.Revision, Reason: req.Reason,
	})
	if err != nil {
		return nil, err
	}
	return &types.CreditSolDepositResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.CreditSolDepositData{OrderIdx: v.OrderIdx, UserIdx: v.UserIdx, AmountUsd: v.AmountUSD, VoucherIdx: v.VoucherIdx, CreditedAt: v.CreditedAt}}, nil
}
