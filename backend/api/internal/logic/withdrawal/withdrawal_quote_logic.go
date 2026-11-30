// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package withdrawal

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	wd "github.com/0xabcd-k/DexWallet/backend/logic/withdrawal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type WithdrawalQuoteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWithdrawalQuoteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WithdrawalQuoteLogic {
	return &WithdrawalQuoteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WithdrawalQuoteLogic) WithdrawalQuote(req *types.WithdrawalQuoteRequest) (resp *types.WithdrawalResponse, err error) {
	a, err := httpapi.WithdrawalAppActor(l.ctx)
	if err != nil {
		return nil, err
	}
	secret := l.svcCtx.Config.IDSecret
	row, err := l.svcCtx.Withdrawals.QuoteOrder(l.ctx, a.Actor, wd.QuoteRequest{AssetID: req.AssetId, Recipient: req.Recipient, TotalUSD: req.TotalUsd, PublicKey: req.PublicKey})
	return httpapi.WithdrawalReply(l.ctx, secret, row, err)
}
