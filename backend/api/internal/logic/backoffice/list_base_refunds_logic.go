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

type ListBaseRefundsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListBaseRefundsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListBaseRefundsLogic {
	return &ListBaseRefundsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListBaseRefundsLogic) ListBaseRefunds(req *types.MerchantApplicationListRequest) (resp *types.BaseRefundListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.BaseRefunds(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.BaseRefundData, 0, len(rows))
	for _, r := range rows {
		item, e := baseRefundData(s, r)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return &types.BaseRefundListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.BaseRefundListData{Items: items}}, nil
}

func baseRefundData(s *domain.Service, r domain.BaseRefundRecord) (v types.BaseRefundData, err error) {
	if v.Idx, err = s.Idx(domain.BaseRefundRealm, r.Id); err != nil {
		return
	}
	if v.PaymentIdx, err = s.Idx(domain.PaymentRealm, r.OrderId); err != nil {
		return
	}
	if v.MerchantIdx, err = s.Idx(domain.MerchantProfile, r.MerchantID); err != nil {
		return
	}
	v.OrderNo, v.MerchantName, v.Recipient, v.PaymentHash = r.OrderNo, r.MerchantName, r.Recipient, r.PaymentHash
	if r.CombinedBaseId.Valid {
		v.BalanceUsd = r.BalanceUsd.StringFixed(2)
	}
	v.PrincipalEth, v.PrincipalUsdc = domain.BaseRefundPrincipal(r.MerchantBaseRefund)
	v.FeeCapEth, v.RefundUsdPerUsdc = r.FeeCapWei.Shift(-18).String(), r.UsdPerUsdc
	v.FeeCapUsd, v.PrincipalUsd, v.RefundUsdPerEth = r.FeeCapUsd.StringFixed(2), r.PrincipalUsd.StringFixed(2), r.UsdPerEth
	v.State, v.Reason, v.ReviewReason, v.PayoutHash = r.State, r.Reason, r.ReviewReason, r.PayoutHash
	if r.PayoutId.Valid {
		v.MerchantGasEth = r.MerchantWei.Shift(-18).String()
	}
	if r.ChargedFeeUsd.Valid {
		v.ChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
	}
	v.SubmittedAt = r.SubmittedAt.Time.UnixMilli()
	return v, nil
}
