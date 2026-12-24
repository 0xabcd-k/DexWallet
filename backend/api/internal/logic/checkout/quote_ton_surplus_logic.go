// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	"github.com/0xabcd-k/DexWallet/backend/apperror"
	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteTonSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteTonSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteTonSurplusLogic {
	return &QuoteTonSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteTonSurplusLogic) QuoteTonSurplus(req *types.TonSurplusQuoteRequest) (resp *types.TonSurplusResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	cfg := l.svcCtx.Config.Withdrawal
	if cfg == nil || cfg.TONPreview == nil || l.svcCtx.ChainAssets == nil {
		return nil, apperror.New(apperror.ServiceUnavailable, nil)
	}
	v, e := l.svcCtx.Backoffice.QuoteTONSurplus(l.ctx, l.svcCtx.ChainAssets, *cfg.TONPreview, actor, tonWalletProof(req.Access), req.EventIdx)
	if e != nil {
		return nil, e
	}
	d := tonSurplusItem(v)
	return &types.TonSurplusResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
