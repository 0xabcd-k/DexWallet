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

type AdminChainUsdLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAdminChainUsdLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AdminChainUsdLogic {
	return &AdminChainUsdLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AdminChainUsdLogic) AdminChainUsd(req *types.AdminChainUsdRequest) (resp *types.AdminChainUsdResponse, err error) {

	a, err := domain.Authorized(l.ctx)
	if err != nil {
		return nil, err
	}
	report, err := l.svcCtx.Backoffice.AdminChainUSD(l.ctx, a.Actor, req.Scope, req.Page)
	if err != nil {
		return nil, err
	}
	data := types.AdminChainUsdData{AsOf: report.AsOf.UnixMilli(), Deposits: report.Deposits, Payments: report.Payments, IssueCount: report.IssueCount,
		Count: report.Count, HasMore: report.HasMore, Items: make([]types.ChainUsdItem, 0, len(report.Items))}
	for _, v := range report.Items {
		data.Items = append(data.Items, types.ChainUsdItem{Kind: v.Kind, Network: v.Network, AssetId: v.AssetID, QuoteIdx: v.QuoteIdx, Transaction: v.Transaction,
			Quantity: v.Quantity, OrderIdx: v.OrderIdx, OrderNo: v.OrderNo, UserIdx: v.UserIdx, MerchantIdx: v.MerchantIdx, ChainUsd: v.ChainUSD, BalanceUsd: v.BalanceUSD,
			ExpectedUsd: v.ExpectedUSD, RecordedUsd: v.RecordedUSD, PostedUsd: v.PostedUSD, VoucherIdx: v.VoucherIdx, LinkedVoucherIdx: v.LinkedVoucherIdx,
			Observed: v.Observed, Issues: v.Issues})
	}
	return &types.AdminChainUsdResponse{Code: httpapi.SuccessCode, Message: "OK", TraceId: httpapi.TraceID(l.ctx), Data: data}, nil
}
