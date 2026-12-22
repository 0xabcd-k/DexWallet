// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/zeromicro/go-zero/core/logx"
)

type OwnMerchantStatementLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOwnMerchantStatementLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OwnMerchantStatementLogic {
	return &OwnMerchantStatementLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OwnMerchantStatementLogic) OwnMerchantStatement(req *types.MerchantStatementRequest) (resp *types.MerchantStatementResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	result, err := s.OwnMerchantStatement(l.ctx, a.Actor, domain.StatementFilter{
		Mode: req.Mode, View: req.View, Page: req.Page, FromDate: req.FromDate, ToDate: req.ToDate, OrderNo: req.OrderNo, SettlementIdx: req.SettlementIdx,
	})
	if err != nil {
		return nil, err
	}
	data := types.MerchantStatementData{State: result.State, Limit: result.Limit, HasMore: result.HasMore, Items: make([]types.MerchantStatementItem, 0, len(result.Items))}
	for _, item := range result.Items {
		idx, err := s.Idx(item.Realm, item.ReferenceID)
		if err != nil {
			return nil, err
		}
		data.Items = append(data.Items, types.MerchantStatementItem{
			OccurredAt: item.At.UnixMilli(), Kind: item.Kind, ReferenceIdx: idx, OrderNo: item.OrderNo,
			PayableDeltaUsd: item.Payable.StringFixed(2), RefundHeldDeltaUsd: item.RefundHeld.StringFixed(2),
			SettlementHeldDeltaUsd: item.SettlementHeld.StringFixed(2), AvailableDeltaUsd: item.Available().StringFixed(2),
		})
	}
	return &types.MerchantStatementResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
