// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.2

package backoffice

import (
	"context"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/httpapi"
	domain "github.com/0xabcd-k/DexWallet/backend/logic/backoffice"
	"github.com/0xabcd-k/DexWallet/backend/logic/chainassets"
	"github.com/shopspring/decimal"

	"github.com/0xabcd-k/DexWallet/backend/api/internal/svc"
	"github.com/0xabcd-k/DexWallet/backend/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type ListSolRefundsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewListSolRefundsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListSolRefundsLogic {
	return &ListSolRefundsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ListSolRefundsLogic) ListSolRefunds(req *types.MerchantApplicationListRequest) (resp *types.SolRefundListResponse, err error) {
	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	s := l.svcCtx.Backoffice
	rows, err := s.SolRefunds(l.ctx, a.Actor, queuePage(req))
	if err != nil {
		return nil, err
	}
	items := make([]types.SolRefundData, 0, len(rows))
	for _, r := range rows {
		item, e := solRefundData(s, r)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return &types.SolRefundListResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: types.SolRefundListData{Items: items}}, nil
}

func solRefundData(s *domain.Service, r domain.SolRefundRecord) (v types.SolRefundData, err error) {
	if v.Idx, err = s.Idx(domain.SolRefundRealm, r.Id); err != nil {
		return
	}
	if v.PaymentIdx, err = s.Idx(domain.PaymentRealm, r.OrderId); err != nil {
		return
	}
	if v.MerchantIdx, err = s.Idx(domain.MerchantProfile, r.MerchantID); err != nil {
		return
	}
	v.OrderNo, v.MerchantName, v.Recipient, v.PaymentSignature = r.OrderNo, r.MerchantName, r.Recipient, r.PaymentSignature
	v.FeeCapSol, v.PrincipalSol = decimal.New(r.FeeCapLamports, -9).String(), decimal.New(r.PrincipalLamports, -9).String()
	v.FeeCapUsd, v.PrincipalUsd, v.RefundUsdPerSol = r.FeeCapUsd.StringFixed(2), r.PrincipalUsd.StringFixed(2), r.UsdPerSol
	if r.CombinedAttemptId.Valid {
		v.BalanceUsd = r.BalanceUsd.StringFixed(2)
	}
	if r.PrincipalTokenAtoms > 0 {
		v.PrincipalSol = ""
		amount := decimal.New(r.PrincipalTokenAtoms, -6).String()
		if r.AssetId == chainassets.SolanaDevnetUSDC {
			v.PrincipalUsdc, v.RefundUsdPerUsdc = amount, r.UsdPerToken
		} else {
			v.PrincipalTestUsdt, v.RefundUsdPerTestUsdt, v.TestUsdtAssetId = amount, r.UsdPerToken, r.AssetId
		}
		v.FundingCapSol, v.FundingCapUsd = decimal.New(r.FundingCapLamports, -9).String(), r.FundingCapUsd.StringFixed(2)
		if r.ChargedFeeUsd.Valid {
			v.ChargedFundingUsd = r.ChargedFundingUsd.StringFixed(2)
		}
	}
	v.State, v.Reason, v.ReviewReason = r.State, r.Reason, r.ReviewReason
	v.PayoutSignature = r.PayoutSignature
	if r.PayoutId.Valid {
		v.MerchantGasSol = decimal.New(r.MerchantLamports, -9).String()
	}
	if r.ChargedFeeUsd.Valid {
		v.ChargedFeeUsd = r.ChargedFeeUsd.Decimal.StringFixed(2)
	}
	v.SubmittedAt = r.SubmittedAt.Time.UnixMilli()
	if r.ReviewedAt.Valid {
		v.ReviewedAt = r.ReviewedAt.Time.UnixMilli()
	}
	return v, nil
}
