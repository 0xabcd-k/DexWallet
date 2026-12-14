// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type QuoteCombinedBaseReturnLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewQuoteCombinedBaseReturnLogic(ctx context.Context, svcCtx *svc.ServiceContext) *QuoteCombinedBaseReturnLogic {
	return &QuoteCombinedBaseReturnLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *QuoteCombinedBaseReturnLogic) QuoteCombinedBaseReturn(req *types.CombinedBaseReturnRequest) (resp *types.CombinedBaseReturnsResponse, err error) {
	s, actor, err := baseReturnService(l.ctx, l.svcCtx)
	if err != nil {
		return nil, err
	}
	if err = s.Quote(l.ctx, l.svcCtx.ChainAssets, actor, req.ShareToken, req.IncomingHash); err != nil {
		return nil, err
	}
	return baseReturnList(l.ctx, s, actor.UserID, req.ShareToken)
}
