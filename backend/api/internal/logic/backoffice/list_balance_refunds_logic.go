// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListBalanceRefundsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListBalanceRefundsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListBalanceRefundsLogic {
	return &ListBalanceRefundsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListBalanceRefundsLogic) ListBalanceRefunds(req *types.MerchantApplicationListRequest) (resp *types.BalanceRefundListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.BalanceRefunds(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.BalanceRefundData, 0, len(rows))
	for _, r := range rows {
		item, e := balanceRefundData(s, r)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return &types.BalanceRefundListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.BalanceRefundListData{Items: items}}, nil
}

func balanceRefundData(s *domain.Service, r domain.BalanceRefundRecord) (v types.BalanceRefundData, err error) {
	if v.Idx, err = s.Idx(domain.RefundRealm, r.ID); err != nil {
		return
	}
	if v.PaymentIdx, err = s.Idx(domain.PaymentRealm, r.OrderID); err != nil {
		return
	}
	if v.MerchantIdx, err = s.Idx(domain.MerchantProfile, r.MerchantID); err != nil {
		return
	}
	if v.PayerIdx, err = s.Idx(domain.Product, r.PayerID); err != nil {
		return
	}
	v.OrderNo, v.MerchantName, v.AmountUsd, v.Attempt = r.OrderNo, r.MerchantName, r.AmountUSD.StringFixed(2), r.Attempt
	v.State, v.Reason, v.ReviewReason = r.State, r.Reason, r.ReviewReason
	v.CreatedAt = r.CreatedAt.UnixMilli()
	if r.ReviewedAt.Valid {
		v.ReviewedAt = r.ReviewedAt.Time.UnixMilli()
	}
	return v, nil
}
