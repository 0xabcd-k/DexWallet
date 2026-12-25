// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	bo "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteTonShortfallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteTonShortfallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteTonShortfallLogic {
	return &QuoteTonShortfallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteTonShortfallLogic) QuoteTonShortfall(req *types.TonShortfallQuoteRequest) (resp *types.TonShortfallResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	access := bo.ShortfallAccess{PublicKey: req.PublicKey, AssetID: req.AssetId, Wallet: req.Wallet, Until: req.ReadUntil, Signature: req.ReadSignature}
	v, e := l.svcCtx.Backoffice.QuoteTONShortfall(l.ctx, l.svcCtx.ChainAssets, actor, access, req.AttemptIdx)
	if e != nil {
		return nil, e
	}
	return &types.TonShortfallResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: tonShortfallItem(v)}, nil
}
