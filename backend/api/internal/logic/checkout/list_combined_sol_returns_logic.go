// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package checkout

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListCombinedSolReturnsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListCombinedSolReturnsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListCombinedSolReturnsLogic {
	return &ListCombinedSolReturnsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListCombinedSolReturnsLogic) ListCombinedSolReturns(req *types.CombinedSolReturnsRequest) (resp *types.CombinedSolReturnsResponse, err error) {
	svc, actor, e := combinedReturnService(l.ctx, l.svcCtx)
	if e != nil {
		return nil, e
	}
	rows, e := svc.List(l.ctx, actor.UserID, req.ShareToken)
	if e != nil {
		return nil, e
	}
	items := make([]types.CombinedSolReturnData, 0, len(rows))
	for _, r := range rows {
		view := combinedReturnView(r)
		previous, err := svc.PriorAttempts(l.ctx, r)
		if err != nil {
			return nil, err
		}
		for _, a := range previous {
			view.PriorAttempts = append(view.PriorAttempts, types.SolReturnPriorAttempt{Signature: a.Signature, Outcome: a.Outcome, NetworkFeeSol: decimal.New(a.NetworkFee, -9).String(), FeeBearer: a.Bearer})
		}
		items = append(items, view)
	}
	return &types.CombinedSolReturnsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.CombinedSolReturnsData{Items: items}}, nil
}
