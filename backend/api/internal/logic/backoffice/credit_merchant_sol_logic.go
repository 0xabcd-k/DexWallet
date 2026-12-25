// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreditMerchantSolLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreditMerchantSolLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreditMerchantSolLogic {
	return &CreditMerchantSolLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreditMerchantSolLogic) CreditMerchantSol(req *types.CreditMerchantSolRequest) (resp *types.CreditMerchantSolResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	v, err := l.svcCtx.Backoffice.CreditMerchantSol(l.ctx, a.Actor, domain.MerchantSolCreditRequest{
		OrderIdx: req.OrderIdx, QuoteIdx: req.QuoteIdx, MerchantIdx: req.MerchantIdx, UserIdx: req.UserIdx, AmountUSD: req.AmountUsd, BalanceUSD: req.BalanceUsd,
		Signature: req.Signature, Revision: req.Revision, Reason: req.Reason,
	})
	if err != nil {
		return nil, err
	}
	return &types.CreditMerchantSolResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx),
		Data: types.CreditMerchantSolData{OrderIdx: v.OrderIdx, MerchantIdx: v.MerchantIdx, AmountUsd: v.AmountUSD, VoucherIdx: v.VoucherIdx, CreditedAt: v.CreditedAt}}, nil
}
