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

type ListSolSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListSolSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListSolSurplusLogic {
	return &ListSolSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListSolSurplusLogic) ListSolSurplus(req *types.SolSurplusListRequest) (resp *types.SolSurplusListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, more, e := l.svcCtx.Backoffice.ListSolSurplus(l.ctx, actor, walletProof(req.Access), req.Page)
	if e != nil {
		return nil, e
	}
	d := types.SolSurplusListData{Items: make([]types.SolSurplusItem, 0, len(v)), HasMore: more}
	for _, item := range v {
		d.Items = append(d.Items, surplusItem(item))
	}
	return &types.SolSurplusListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
