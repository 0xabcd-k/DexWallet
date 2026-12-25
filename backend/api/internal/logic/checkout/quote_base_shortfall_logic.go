// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteBaseShortfallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteBaseShortfallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteBaseShortfallLogic {
	return &QuoteBaseShortfallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteBaseShortfallLogic) QuoteBaseShortfall(req *types.BaseShortfallQuoteRequest) (resp *types.BaseShortfallResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	access := bo.ShortfallAccess{AssetID: req.AssetId, Wallet: req.Wallet, Until: req.ReadUntil, Signature: req.ReadSignature}
	v, e := l.svcCtx.Backoffice.QuoteBaseShortfall(l.ctx, l.svcCtx.ChainAssets, actor, access, req.AttemptIdx)
	if e != nil {
		return nil, e
	}
	return &types.BaseShortfallResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: baseShortfallItem(v)}, nil
}
