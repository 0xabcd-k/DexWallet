// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteSolSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteSolSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteSolSurplusLogic {
	return &QuoteSolSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteSolSurplusLogic) QuoteSolSurplus(req *types.SolSurplusQuoteRequest) (resp *types.SolSurplusResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.QuoteSolSurplus(l.ctx, l.svcCtx.ChainAssets, actor, walletProof(req.Access), req.EventIdx)
	if e != nil {
		return nil, e
	}
	d := surplusItem(v)
	return &types.SolSurplusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
