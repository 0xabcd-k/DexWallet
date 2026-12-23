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

type AdminReviewsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminReviewsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminReviewsLogic {
	return &AdminReviewsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminReviewsLogic) AdminReviews(req *types.AdminReviewsRequest) (resp *types.AdminReviewsResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	rows, more, err := l.svcCtx.Backoffice.AdminReviews(l.ctx, a.Actor, req.View, req.Scope, req.Page)
	if err != nil {
		return nil, err
	}
	d := types.AdminReviewsData{Items: make([]types.AdminReviewItem, 0, len(rows)), HasMore: more}
	for _, r := range rows {
		item := types.AdminReviewItem{Reference: r.Reference, Kind: r.Kind, Idx: r.Idx, UserIdx: r.UserIdx, MerchantIdx: r.MerchantIdx, OrderNo: r.OrderNo,
			AssetId: r.Asset, Recipient: r.Recipient, AmountUsd: r.Amount.StringFixed(2), State: r.State, SubmittedAt: r.SubmittedAt.UnixMilli(), Reason: r.Reason,
			Action: r.Action, Before: r.Before, After: r.After, ReviewerIdx: r.ReviewerIdx, OperatorName: r.OperatorName, ReviewReason: r.ReviewReason, TraceId: r.TraceID}
		if r.Held.Valid {
			item.HeldUsd = r.Held.Decimal.StringFixed(2)
		}
		if r.Action != "" {
			item.ReviewedAt = r.EventAt.UnixMilli()
		}
		d.Items = append(d.Items, item)
	}
	return &types.AdminReviewsResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: d}, nil
}
