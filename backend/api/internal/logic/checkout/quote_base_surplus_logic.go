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

type QuoteBaseSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteBaseSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteBaseSurplusLogic {
	return &QuoteBaseSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteBaseSurplusLogic) QuoteBaseSurplus(req *types.BaseSurplusQuoteRequest) (resp *types.BaseSurplusResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, e := l.svcCtx.Backoffice.QuoteBaseSurplus(l.ctx, l.svcCtx.ChainAssets, actor, baseWalletProof(req.Access), req.EventIdx)
	if e != nil {
		return nil, e
	}
	d := baseSurplusItem(v)
	return &types.BaseSurplusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
