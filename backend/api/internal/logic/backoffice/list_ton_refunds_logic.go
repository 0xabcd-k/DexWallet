// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListTonRefundsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListTonRefundsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListTonRefundsLogic {
	return &ListTonRefundsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListTonRefundsLogic) ListTonRefunds(req *types.MerchantApplicationListRequest) (resp *types.TonRefundListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.TONRefunds(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.TonRefundData, 0, len(rows))
	for _, r := range rows {
		item, e := tonRefundData(s, r)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return &types.TonRefundListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.TonRefundListData{Items: items}}, nil
}

func tonRefundData(s *domain.Service, r domain.TONRefundRecord) (v types.TonRefundData, err error) {
	if v.Idx, err = s.Idx(domain.TONRefundRealm, r.Id); err != nil {
		return
	}
	if v.PaymentIdx, err = s.Idx(domain.PaymentRealm, r.OrderId); err != nil {
		return
	}
	if v.MerchantIdx, err = s.Idx(domain.MerchantProfile, r.MerchantID); err != nil {
		return
	}
	v.OrderNo, v.MerchantName, v.Recipient, v.PaymentHash = r.OrderNo, r.MerchantName, r.Recipient, r.PaymentHash
	if r.CombinedTonId.Valid {
		v.BalanceUsd = r.BalanceUsd.StringFixed(2)
	}
	if r.PrincipalUsdtAtoms > 0 {
		v.PrincipalUsdt = decimal.New(r.PrincipalUsdtAtoms, -6).String()
		v.RefundUsdPerUsdt = r.UsdPerUsdt
		v.FundingCapTon = decimal.New(r.FundingCapNano, -9).String()
		if r.State == domain.RefundCompleted {
			v.FundingTon = decimal.New(r.FundingNano, -9).String()
		}
	} else {
		v.PrincipalTon = decimal.New(r.PrincipalNano, -9).String()
	}
	v.FeeCapTon = decimal.New(r.FeeCapNano, -9).String()
	v.ReceiveHash = r.ReceiveHash.String
	v.FeeCapUsd, v.PrincipalUsd, v.RefundUsdPerTon = r.FeeCapUsd.StringFixed(2), r.PrincipalUsd.StringFixed(2), r.UsdPerTon
	v.State, v.Reason, v.ReviewReason, v.BodyHash = r.State, r.Reason, r.ReviewReason, r.BodyHash
	if r.BodyHash != "" {
		v.MerchantGasTon = decimal.New(r.MerchantNano, -9).String()
	}
	if r.ChargedFeeUsd.Valid {
		v.ChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
	}
	v.SubmittedAt = r.SubmittedAt.Time.UnixMilli()
	return v, nil
}
