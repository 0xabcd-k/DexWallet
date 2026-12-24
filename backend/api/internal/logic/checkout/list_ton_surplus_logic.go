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

type ListTonSurplusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListTonSurplusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListTonSurplusLogic {
	return &ListTonSurplusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListTonSurplusLogic) ListTonSurplus(req *types.TonSurplusListRequest) (resp *types.TonSurplusListResponse, err error) {
	actor, e := surplusActor(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	v, more, e := l.svcCtx.Backoffice.ListTONSurplus(l.ctx, actor, tonWalletProof(req.Access), req.Page)
	if e != nil {
		return nil, e
	}
	d := types.TonSurplusListData{Items: make([]types.TonSurplusItem, 0, len(v)), HasMore: more}
	for _, item := range v {
		d.Items = append(d.Items, tonSurplusItem(item))
	}
	return &types.TonSurplusListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
