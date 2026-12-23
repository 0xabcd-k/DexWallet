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

type ListBaseSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListBaseSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListBaseSurplusLogic {
	return &ListBaseSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListBaseSurplusLogic) ListBaseSurplus(req *types.BaseSurplusListRequest) (resp *types.BaseSurplusListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, more, e := l.svcCtx.Backoffice.ListBaseSurplus(l.ctx, actor, baseWalletProof(req.Access), req.Page)
	if e != nil {
		return nil, e
	}
	d := types.BaseSurplusListData{Items: make([]types.BaseSurplusItem, 0, len(v)), HasMore: more}
	for _, item := range v {
		d.Items = append(d.Items, baseSurplusItem(item))
	}
	return &types.BaseSurplusListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
