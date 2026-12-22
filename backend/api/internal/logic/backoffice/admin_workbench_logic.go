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

type AdminWorkbenchLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminWorkbenchLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminWorkbenchLogic {
	return &AdminWorkbenchLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminWorkbenchLogic) AdminWorkbench(req *types.AdminWorkbenchRequest) (resp *types.AdminWorkbenchResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	stats, rows, err := l.svcCtx.Backoffice.AdminWorkbench(l.ctx, a.Actor, req.Scope, req.Sort, req.Page)
	if err != nil {
		return nil, err
	}
	d := types.AdminWorkbenchData{AsOf: stats.AsOf.UnixMilli(), Review: stats.Review, Payment: stats.Payment, Refund: stats.Refund,
		Settlement: stats.Settlement, Delivery: stats.Delivery, Items: make([]types.AdminWorkbenchItem, 0, len(rows))}
	for _, r := range rows {
		v := types.AdminWorkbenchItem{QuoteIdx: r.QuoteIdx, EventIdx: r.EventIdx, ReviewOwner: r.ReviewOwner, Kind: r.Kind, Idx: r.Idx, MerchantIdx: r.MerchantIdx, UserIdx: r.UserIdx, Version: r.Version,
			OrderNo: r.OrderNo, State: r.State, AssetId: r.Asset, Quantity: r.Quantity, Reference: r.Reference, Reason: r.Reason, Attempts: r.Attempts, HttpStatus: r.HTTPStatus}
		if r.ReviewDueAt.Valid {
			v.ReviewDueAt = r.ReviewDueAt.Time.UnixMilli()
		}
		if r.Since.Valid {
			v.SinceAt = r.Since.Time.UnixMilli()
		}
		if r.Amount.Valid {
			v.AmountUsd = r.Amount.Decimal.StringFixed(2)
		}
		d.Items = append(d.Items, v)
	}
	return &types.AdminWorkbenchResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
