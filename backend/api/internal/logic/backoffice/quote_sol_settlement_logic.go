// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteSolSettlementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteSolSettlementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteSolSettlementLogic {
	return &QuoteSolSettlementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteSolSettlementLogic) QuoteSolSettlement(req *types.QuoteSolSettlementRequest) (resp *types.SolSettlementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	svc := l.svcCtx.Backoffice
	v, err := svc.QuoteSettlement(l.ctx, a.Actor, l.svcCtx.ChainAssets, req.AddressVersion, req.AmountUsd, req.TonPublicKey)
	if err != nil {
		return nil, err
	}
	return settlementReply(l.ctx, svc, v)
}
